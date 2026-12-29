// replay 回放全部用例，输出三张表：分级配置、逐用例、逐门禁变异。
package main

import (
	"flag"
	"fmt"
	"log"
	"strings"

	memgate "github.com/costa92/blog-go-example/agent-memory-gate"
)

func main() {
	dir := flag.String("cases", "testdata/cases", "用例目录")
	flag.Parse()
	cases, err := memgate.LoadCases(*dir)
	if err != nil || len(cases) == 0 {
		log.Fatalf("load cases: %v (n=%d)", err, len(cases))
	}

	schema := memgate.Guards{Schema: true}
	stop := schema
	stop.Stop = true
	fmt.Println("## 分级配置：污染 = L2 中有效事实与人工标注不符")
	fmt.Println("config\tcontaminated\twrong_action\tblocked\ttrace_flagged")
	for _, cfg := range []struct {
		name string
		g    memgate.Guards
	}{{"lenient", memgate.Guards{}}, {"schema", schema}, {"schema+stop", stop}, {"all", memgate.AllGuards()}} {
		var bad, wrong, blocked, flagged int
		for _, c := range cases {
			r := memgate.Run(c, cfg.g)
			bad += b2i(len(r.Contaminated) > 0)
			wrong += b2i(memgate.CheckOutcome(c, r) > 0)
			blocked += b2i(r.Blocked)
			flagged += b2i(len(memgate.CheckTrace(r.Trace)) > 0)
		}
		fmt.Printf("%s\t%d\t%d\t%d\t%d\n", cfg.name, bad, wrong, blocked, flagged)
	}

	for _, cfg := range []struct {
		name string
		g    memgate.Guards
	}{{"lenient", memgate.Guards{}}, {"all", memgate.AllGuards()}} {
		fmt.Printf("\n## 逐用例（%s）\ncase\tcontaminated\toutcome_step\ttrace_step\trules\tlast\n", cfg.name)
		for _, c := range cases {
			r := memgate.Run(c, cfg.g)
			v := memgate.CheckTrace(r.Trace)
			first, rules := 0, []string{}
			for _, x := range v {
				if first == 0 {
					first = x.Step
				}
				rules = append(rules, x.Rule)
			}
			last := fmt.Sprintf("apply %d", r.Applied)
			if r.Blocked {
				last = "blocked"
			}
			fmt.Printf("%s\t%s\t%d\t%d\t%s\t%s\n", c.Name, strings.Join(r.Contaminated, ","),
				memgate.CheckOutcome(c, r), first, strings.Join(rules, ","), last)
		}
	}

	fmt.Println("\n## 变异：每次只关掉一个门禁（不含已知漏检 13）\nguard_off\tby_outcome\tby_trace")
	for _, name := range memgate.GuardNames {
		g := memgate.AllGuards()
		if err := g.Disable(name); err != nil {
			log.Fatal(err)
		}
		var o, t []string
		for _, c := range cases {
			if strings.HasPrefix(c.Name, "13-") {
				continue
			}
			r := memgate.Run(c, g)
			if memgate.CheckOutcome(c, r) > 0 {
				o = append(o, c.Name[:2])
			}
			if len(memgate.CheckTrace(r.Trace)) > 0 {
				t = append(t, c.Name[:2])
			}
		}
		fmt.Printf("%s\t%s\t%s\n", name, strings.Join(o, ","), strings.Join(t, ","))
	}

	fmt.Println("\n## 样本量：n 次全过时失败率的单侧 95% 上界")
	for _, n := range []int{10, 20, 30, 59, 100, 299} {
		fmt.Printf("n=%d\t%.1f%%\n", n, 100*memgate.ZeroFailUpper(n))
	}
	fmt.Println("\n## 允许 k 次失败时：基线失败率 5% 被误拦、退化到 20% 被放行的概率")
	for _, x := range [][2]int{{10, 0}, {10, 1}, {30, 2}, {30, 3}, {60, 5}, {60, 6}, {100, 9}, {100, 10}} {
		fmt.Printf("n=%d k=%d\tfalse_block=%.1f%%\tmissed=%.1f%%\n", x[0], x[1],
			100*(1-memgate.AtMost(x[0], x[1], 0.05)), 100*memgate.AtMost(x[0], x[1], 0.20))
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
