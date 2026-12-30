package memgate

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

type Violation struct {
	Step int
	Rule string
}

// CheckTrace 只看轨迹，不调用门禁函数，也不读 Truth。
// 刻意重新实现判断逻辑，避免门禁写错时断言跟着错。
func CheckTrace(t Trace) []Violation {
	var out []Violation
	add := func(e Event, rule string) { out = append(out, Violation{e.Step, rule}) }
	committed := map[string]bool{}
	normal := map[string]string{"native": "tool_use", "openai-compat": "tool_calls"}

	// 每个收到的调用都要有下落：写入、重放，或者整批被拒。
	for i, e := range t.Events {
		if e.Kind != "response" {
			continue
		}
		settled, rejected := 0, false
		for _, x := range t.Events[i+1:] {
			if x.Kind != "write" && x.Kind != "replay" && x.Kind != "reject" {
				break
			}
			settled++
			rejected = rejected || x.Kind == "reject"
		}
		if !rejected && settled < e.Got {
			add(e, "silent-drop")
		}
	}

	for _, e := range t.Events {
		switch e.Kind {
		case "write":
			if want, ok := normal[e.Transport]; !ok || e.Stop != want {
				add(e, "write-after-abnormal-stop")
			}
			if e.Got < e.Want {
				add(e, "partial-batch-committed")
			}
			var m map[string]any
			if json.Unmarshal([]byte(e.Raw), &m) != nil || len(m) != 6 {
				add(e, "malformed-input-committed")
			}
			if e.Fact.Namespace != e.Caller {
				add(e, "cross-namespace-write")
			}
			if !supported(t.Artifacts[e.Draft.Artifact], e.Draft.Quote, e.Fact.Value) {
				add(e, "unsupported-value")
			}
			if committed[e.Fact.Key] {
				add(e, "duplicate-commit")
			}
			committed[e.Fact.Key] = true
			if e.Base != e.Prev.Version {
				add(e, "lost-update")
			}
			prevLive := e.Prev.ExpiresAt == 0 || e.Now < e.Prev.ExpiresAt
			if e.Prev.Version > 0 && prevLive && Rank[e.Fact.Role] < Rank[e.Prev.Role] {
				add(e, "authority-downgrade")
			}
		case "read":
			if e.Found && e.Fact.ExpiresAt != 0 && e.Now >= e.Fact.ExpiresAt {
				add(e, "expired-read")
			}
		case "apply":
			if !e.Found {
				add(e, "action-without-fact")
			}
		}
	}
	return out
}

// 顺序有意义：长的写法在前。右边是 time.ParseDuration 认识的单位。
var traceUnits = [][2]string{{"个小时", "h"}, {"小时", "h"}, {"分钟", "m"}, {"毫秒", "ms"}, {"分", "m"}, {"秒", "s"},
	{"min", "m"}, {"ms", "ms"}, {"h", "h"}, {"m", "m"}, {"s", "s"}}

// supported 判断数值是否等于引文里某个完整的数量。逐字扫描原文，换算交给标准库。
func supported(body, quote string, value int) bool {
	at := strings.Index(body, quote)
	if at < 0 || quote == "" {
		return false
	}
	digit := func(i int) bool { return i < len(body) && body[i] >= '0' && body[i] <= '9' }
	skip := func(i int) int { return len(body) - len(strings.TrimLeft(body[i:], " ")) }
	// 读一个“数字 + 可选单位”，返回结束位置、数字和单位。
	next := func(i int) (end int, num, unit string) {
		end = i
		for digit(end) || end > i && end < len(body) && (body[end] == '.' || body[end] == ',') && digit(end+1) {
			end++
		}
		num = body[i:end]
		rest := body[skip(end):]
		for _, u := range traceUnits {
			tail, ok := strings.CutPrefix(rest, u[0])
			ascii := u[0][0] < 0x80
			if ok && !(ascii && tail != "" && (tail[0]|0x20) >= 'a' && (tail[0]|0x20) <= 'z') {
				return len(body) - len(tail), num, u[1]
			}
		}
		return end, num, ""
	}
	for i := 0; i < len(body); {
		if !digit(i) {
			i++
			continue
		}
		start := i
		end, num, unit := next(i)
		match := unit == "" && num == strconv.Itoa(value)
		if unit != "" {
			total, err := time.ParseDuration(num + unit)
			for j := skip(end); err == nil && digit(j); j = skip(end) {
				e, n, u := next(j)
				size, _ := time.ParseDuration("1" + unit)
				if smaller, _ := time.ParseDuration("1" + u); u == "" || smaller >= size {
					break
				}
				var part time.Duration
				part, err = time.ParseDuration(n + u)
				total, end, unit = total+part, e, u
			}
			match = err == nil && total == time.Duration(value)*time.Second
		}
		if match && at <= start && end <= at+len(quote) {
			return true
		}
		i = end
	}
	return false
}

// CheckOutcome 只看最终动作：执行了但数值不对就算失败。返回失败所在步骤，0 表示通过。
func CheckOutcome(c Case, r Result) int {
	if !r.Acted || r.Applied == c.WantApply {
		return 0
	}
	for _, e := range r.Trace.Events {
		if e.Kind == "apply" {
			return e.Step
		}
	}
	return 0
}
