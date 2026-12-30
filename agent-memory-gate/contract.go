// Package memgate 是文章《多智能体记忆写入与轨迹一致性》的教学实现：
// 网关层契约校验、带幂等与版本检查的事实存储、轨迹断言和离线回放。
package memgate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Draft 是模型在 memory_write 工具里给出的参数。TTL、角色和幂等键不在里面：
// 这些由编排器决定，模型没有机会填。
type Draft struct {
	Namespace   string `json:"namespace"`
	Subject     string `json:"subject"`
	Artifact    string `json:"artifact"`
	Quote       string `json:"quote"`
	BaseVersion int    `json:"base_version"`
	Value       int    `json:"value"`
}

// Usable 判断一次响应的工具参数能不能交给解析器。
// 用允许名单：以后新增的停止原因默认不可用。
func Usable(transport, stop string) bool {
	switch transport {
	case "native":
		return stop == "tool_use"
	case "openai-compat":
		return stop == "tool_calls"
	}
	return false
}

// ParseStrict 要求字段齐全、没有多余字段、类型正确，并且只有一个 JSON 值。
func ParseStrict(raw string) (Draft, error) {
	var w struct {
		Namespace   *string `json:"namespace"`
		Subject     *string `json:"subject"`
		Artifact    *string `json:"artifact"`
		Quote       *string `json:"quote"`
		BaseVersion *int    `json:"base_version"`
		Value       *int    `json:"value"`
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&w); err != nil {
		return Draft{}, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Draft{}, errors.New("trailing data after JSON value")
	}
	if w.Namespace == nil || w.Subject == nil || w.Artifact == nil ||
		w.Quote == nil || w.BaseVersion == nil || w.Value == nil {
		return Draft{}, errors.New("missing required field")
	}
	if *w.Value <= 0 || *w.BaseVersion < 0 {
		return Draft{}, fmt.Errorf("out of range: value=%d base_version=%d", *w.Value, *w.BaseVersion)
	}
	return Draft{*w.Namespace, *w.Subject, *w.Artifact, *w.Quote, *w.BaseVersion, *w.Value}, nil
}

// ParseLenient 是反例：补上缺的引号和括号，忽略缺字段。
func ParseLenient(raw string) (Draft, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Draft{}, false
	}
	if strings.Count(s, `"`)%2 == 1 {
		s += `"`
	}
	if n := strings.Count(s, "{") - strings.Count(s, "}"); n > 0 {
		s += strings.Repeat("}", n)
	}
	var d Draft
	if err := json.Unmarshal([]byte(s), &d); err != nil {
		return Draft{}, false
	}
	return d, true
}

// 数字后面可以跟时间单位；英文单位取整个单词，避免把 15mb 看成 15 分钟。
var quantity = regexp.MustCompile(`(\d+(?:[.,]\d+)*)\s*(个?小时|分钟|毫秒|分|秒|[A-Za-z]+)?`)

var unitMillis = map[string]float64{"小时": 3600e3, "h": 3600e3, "分钟": 60e3, "分": 60e3, "m": 60e3, "min": 60e3,
	"秒": 1e3, "s": 1e3, "毫秒": 1, "ms": 1}

// span 是原文里的一个数量及其位置。时间已换算成秒，其他数字保持原样。
type span struct {
	start, end int
	value      float64
}

// quantities 找出原文里的数量，把“1 分 30 秒”这类相邻时间合成一个。
func quantities(s string) []span {
	var out []span
	last := 0.0 // 上一段的单位；0 表示上一段不是时间
	for _, m := range quantity.FindAllStringSubmatchIndex(s, -1) {
		n, err := strconv.ParseFloat(s[m[2]:m[3]], 64)
		if err != nil { // 例如 1,015：写法有歧义，不当作依据
			last = 0
			continue
		}
		unit := 0.0
		if m[4] >= 0 {
			unit = unitMillis[strings.TrimPrefix(s[m[4]:m[5]], "个")]
		}
		if unit == 0 {
			out, last = append(out, span{m[2], m[3], n}), 0
			continue
		}
		sec := n * unit / 1000
		if k := len(out) - 1; last > unit && strings.TrimSpace(s[out[k].end:m[0]]) == "" {
			out[k].end, out[k].value = m[1], out[k].value+sec
		} else {
			out = append(out, span{m[0], m[1], sec})
		}
		last = unit
	}
	return out
}

// CheckEvidence 要求引文真实存在于工具产物中，且数值等于引文里某个完整的数量。
// 数量在产物原文里识别，所以引文从“1 分 30 秒”中间截出“30 秒”也不算数。
func CheckEvidence(d Draft, artifacts map[string]string) error {
	body, ok := artifacts[d.Artifact]
	if !ok {
		return fmt.Errorf("artifact %q not found", d.Artifact)
	}
	if d.Quote == "" || !strings.Contains(body, d.Quote) {
		return fmt.Errorf("quote not found in %s", d.Artifact)
	}
	for _, q := range quantities(body) {
		if math.Abs(q.value-float64(d.Value)) > 1e-9 {
			continue
		}
		// 引文可能在原文里出现多次，任何一处完整包含这个数量即可。
		for i := 0; i+len(d.Quote) <= len(body); i++ {
			if strings.HasPrefix(body[i:], d.Quote) && i <= q.start && q.end <= i+len(d.Quote) {
				return nil
			}
		}
	}
	return fmt.Errorf("value %d not in quote %q", d.Value, d.Quote)
}
