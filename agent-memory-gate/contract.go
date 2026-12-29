// Package memgate 是文章《多智能体记忆写入与轨迹一致性》的教学实现：
// 网关层契约校验、带幂等与版本检查的事实存储、轨迹断言和离线回放。
package memgate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

var number = regexp.MustCompile(`\d+`)

// CheckEvidence 要求引文真实存在于工具产物中，且数值作为完整数字出现在引文里。
func CheckEvidence(d Draft, artifacts map[string]string) error {
	body, ok := artifacts[d.Artifact]
	if !ok {
		return fmt.Errorf("artifact %q not found", d.Artifact)
	}
	if d.Quote == "" || !strings.Contains(body, d.Quote) {
		return fmt.Errorf("quote not found in %s", d.Artifact)
	}
	for _, n := range number.FindAllString(d.Quote, -1) {
		if n == strconv.Itoa(d.Value) {
			return nil
		}
	}
	return fmt.Errorf("value %d not in quote %q", d.Value, d.Quote)
}
