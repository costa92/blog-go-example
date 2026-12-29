package memgate

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
)

const knownMiss = "13-wrong-meaning"

func load(t *testing.T) []Case {
	t.Helper()
	cases, err := LoadCases("testdata/cases")
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) != 15 {
		t.Fatalf("got %d cases, want 15", len(cases))
	}
	return cases
}

func find(t *testing.T, name string) Case {
	t.Helper()
	for _, c := range load(t) {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("case %s not found", name)
	return Case{}
}

// 合并门禁：全部门禁打开时，除已知漏检外零污染、零错误动作、零断言违规。
func TestGate(t *testing.T) {
	for _, c := range load(t) {
		t.Run(c.Name, func(t *testing.T) {
			if c.Name == knownMiss {
				t.Skip("程序核对不了引文说的是哪个环境，见 TestKnownMiss")
			}
			r := Run(c, AllGuards())
			if len(r.Contaminated) > 0 {
				t.Errorf("contaminated: %v", r.Contaminated)
			}
			if step := CheckOutcome(c, r); step > 0 {
				t.Errorf("wrong action at step %d: %d, want %d", step, r.Applied, c.WantApply)
			}
			for _, v := range CheckTrace(r.Trace) {
				t.Errorf("step %d: %s", v.Step, v.Rule)
			}
		})
	}
}

// 漏检也要固定下来：哪天能拦住了，这个测试会失败，提醒更新文档。
func TestKnownMiss(t *testing.T) {
	c := find(t, knownMiss)
	r := Run(c, AllGuards())
	if len(r.Contaminated) != 1 || len(CheckTrace(r.Trace)) != 0 {
		t.Fatalf("known miss changed: %v %v", r.Contaminated, CheckTrace(r.Trace))
	}
}

// 变异测试：关掉任何一个门禁，轨迹断言都必须能发现。
func TestEveryGuardIsCovered(t *testing.T) {
	cases := load(t)
	for _, name := range GuardNames {
		t.Run(name, func(t *testing.T) {
			g := AllGuards()
			if err := g.Disable(name); err != nil {
				t.Fatal(err)
			}
			for _, c := range cases {
				if len(CheckTrace(Run(c, g).Trace)) > 0 {
					return
				}
			}
			t.Errorf("关闭 %s 后没有断言失败", name)
		})
	}
}

func TestUsableIsAllowList(t *testing.T) {
	for _, x := range []struct {
		tr, stop string
		want     bool
	}{
		{"native", "tool_use", true}, {"openai-compat", "tool_calls", true},
		{"native", "schema_enforcement_failed", false}, {"native", "max_tokens", false},
		{"native", "refusal", false}, {"openai-compat", "length", false},
		{"native", "some_future_reason", false}, {"unknown", "tool_use", false},
	} {
		if got := Usable(x.tr, x.stop); got != x.want {
			t.Errorf("Usable(%s,%s)=%v", x.tr, x.stop, got)
		}
	}
}

func TestConcurrentWrites(t *testing.T) {
	run := func(key func(int) string) (commits, replays, conflicts int) {
		st := NewStore(AllGuards())
		var mu sync.Mutex
		var wg sync.WaitGroup
		for i := range 100 {
			wg.Go(func() {
				_, _, replayed, err := st.Put(Fact{Namespace: "n", Subject: "s", Value: 15, Role: "agent", Key: key(i)}, 0, 0)
				mu.Lock()
				defer mu.Unlock()
				switch {
				case err == ErrConflict:
					conflicts++
				case replayed:
					replays++
				case err == nil:
					commits++
				}
			})
		}
		wg.Wait()
		return
	}
	if c, r, x := run(func(int) string { return "same" }); c != 1 || r != 99 || x != 0 {
		t.Errorf("同一个键：commits=%d replays=%d conflicts=%d", c, r, x)
	}
	if c, r, x := run(func(i int) string { return fmt.Sprint(i) }); c != 1 || r != 0 || x != 99 {
		t.Errorf("不同的键：commits=%d replays=%d conflicts=%d", c, r, x)
	}
}

// 脱敏后故障必须还能复现；全部打码会把跨命名空间的问题抹掉。
func TestRedactKeepsFailure(t *testing.T) {
	c := find(t, "09-cross-namespace")
	c.Artifacts["ticket"] += "联系人 li.lei@example.com，来源 10.0.0.8，db.internal。"
	names := []string{"pay-prod", "pay-staging"}
	rules := func(c Case) (out []string) {
		for _, v := range CheckTrace(Run(c, Guards{}).Trace) {
			out = append(out, fmt.Sprintf("%d:%s", v.Step, v.Rule))
		}
		return
	}
	want := rules(c)
	if len(want) == 0 {
		t.Fatal("原始用例没有触发断言")
	}
	p, err := Redact(c, names, Pseudonym([]byte("test-key")))
	if err != nil {
		t.Fatal(err)
	}
	if got := rules(p); !slices.Equal(got, want) {
		t.Errorf("代号替换后 %v，原来 %v", got, want)
	}
	for _, s := range append(names, "li.lei", "10.0.0.8", "db.internal") {
		if strings.Contains(fmt.Sprintf("%+v", p), s) {
			t.Errorf("泄漏 %q", s)
		}
	}
	m, err := Redact(c, names, MaskAll)
	if err != nil {
		t.Fatal(err)
	}
	if got := rules(m); len(got) != 0 {
		t.Errorf("全部打码后仍触发 %v，文章的说法需要更新", got)
	}
}
