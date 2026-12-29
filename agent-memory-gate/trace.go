package memgate

import (
	"encoding/json"
	"strconv"
	"strings"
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
			body := t.Artifacts[e.Draft.Artifact]
			tokens := strings.FieldsFunc(e.Draft.Quote, func(r rune) bool { return r < '0' || r > '9' })
			hit := false
			for _, tok := range tokens {
				hit = hit || tok == strconv.Itoa(e.Fact.Value)
			}
			if !hit || !strings.Contains(body, e.Draft.Quote) {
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
