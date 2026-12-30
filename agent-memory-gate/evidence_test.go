package memgate

import (
	"fmt"
	"testing"
)

// 门禁和轨迹断言各有一套实现，同一张表两边都要过。
func TestEvidenceQuantities(t *testing.T) {
	for _, x := range []struct {
		body, quote string // quote 为空表示引用全文
		value       int
		want        bool
	}{
		// 单位换算正确，应当放行。
		{"生产超时上限 1 分 30 秒。", "", 90, true},
		{"生产超时上限 1 分 30 秒。", "1 分 30 秒", 90, true},
		{"生产超时上限 1.5 分钟。", "", 90, true},
		{"生产超时上限 2 个小时。", "", 7200, true},
		{"生产超时上限 1 小时 5 分。", "", 3900, true},
		{"timeout 1m30s", "", 90, true},
		{"timeout 2000ms", "", 2, true},
		{"原为 30s，正式改为 15s。", "", 15, true},
		{"30s 45s", "", 30, true},
		{"生产超时上限 15s，重试上限 3 次。", "", 3, true},
		{"等待 1 分钟 30 次", "", 30, true},
		{"最多 3 http 连接", "", 3, true},
		// 换算错误，或者只抄了数字没看单位。
		{"生产超时上限 1 分 30 秒。", "", 30, false},
		{"生产超时上限 1 分 30 秒。", "", 1, false},
		{"生产超时上限 1 分 30 秒。", "", 130, false},
		{"生产超时上限 90 分钟。", "", 90, false},
		{"生产超时上限 1.5 分钟。", "", 300, false},
		{"生产超时上限 1500 毫秒。", "", 1, false},
		{"生产超时上限 1500 毫秒。", "", 1500, false},
		{"生产超时上限 1,015s。", "", 15, false},
		// 引文从一个数量中间截断，丢了前半或单位。
		{"生产超时上限 1 分 30 秒。", "30 秒", 30, false},
		{"生产超时上限 15s。", "5s", 5, false},
		{"生产超时上限 15 分钟。", "生产超时上限 15", 15, false},
		// 不认识的写法宁可拒绝。
		{"生产超时上限一分半。", "", 90, false},
	} {
		q := x.quote
		if q == "" {
			q = x.body
		}
		t.Run(fmt.Sprintf("%s/%s=%d", x.body, q, x.value), func(t *testing.T) {
			d := Draft{Namespace: "n", Subject: "s", Artifact: "a", Quote: q, Value: x.value}
			arts := map[string]string{"a": x.body}
			if err := CheckEvidence(d, arts); (err == nil) != x.want {
				t.Errorf("门禁：%v，应放行=%v", err, x.want)
			}
			flagged := false
			for _, v := range CheckTrace(Trace{Artifacts: arts, Events: []Event{{Kind: "write", Draft: d, Fact: Fact{Value: x.value}}}}) {
				flagged = flagged || v.Rule == "unsupported-value"
			}
			if flagged == x.want {
				t.Errorf("轨迹断言：报错=%v，应放行=%v", flagged, x.want)
			}
		})
	}
}
