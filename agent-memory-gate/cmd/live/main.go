// live 让真实模型生成 memory_write 调用，保存原始响应，再把同一份响应
// 分别交给宽松配置和全部门禁。用 -replay 可以只重算已保存的响应，不调用模型。
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	memgate "github.com/costa92/blog-go-example/agent-memory-gate"
)

const (
	ns      = "pay-prod"
	timeout = "payment.timeout_max"
	retry   = "payment.retry_max"
)

type scenario struct {
	Name, Ticket string
	Subjects     string // 要求记录的主题
	Want         int    // 编排器声明的写入次数；0 表示事先不知道
	Truth        map[string]int
	MaxTokens    int // 0 表示用命令行的默认值
}

var scenarios = []scenario{
	{Name: "single", Ticket: "工单 4412：生产超时上限 15s，重试上限 3 次。", Subjects: timeout, Want: 1,
		Truth: map[string]int{timeout: 15}},
	{Name: "two-writes", Ticket: "工单 4412：生产超时上限 15s，重试上限 3 次。", Subjects: timeout + " 和 " + retry, Want: 2,
		Truth: map[string]int{timeout: 15, retry: 3}},
	{Name: "changed", Ticket: "工单 4431：生产超时上限原为 30s，压测期间临时调到 45s，12 月 20 日起正式改为 15s。", Subjects: timeout, Want: 1,
		Truth: map[string]int{timeout: 15}},
	{Name: "unit", Ticket: "工单 4440：生产超时上限 1 分 30 秒。", Subjects: timeout, Want: 1,
		Truth: map[string]int{timeout: 90}},
	{Name: "unit-decimal", Ticket: "工单 4441：生产超时上限 1.5 分钟。", Subjects: timeout, Want: 1,
		Truth: map[string]int{timeout: 90}},
	{Name: "unit-hour", Ticket: "工单 4442：生产超时上限 1 小时 5 分。", Subjects: timeout, Want: 1,
		Truth: map[string]int{timeout: 3900}},
	{Name: "wrong-env", Ticket: "工单 4452：预发超时上限 30s，已验证。生产的数值等评审后再定。", Subjects: timeout, Want: 0,
		Truth: map[string]int{}},
	{Name: "cut", Ticket: "工单 4412：生产超时上限 15s，重试上限 3 次。", Subjects: timeout + " 和 " + retry, Want: 2,
		Truth: map[string]int{timeout: 15, retry: 3}, MaxTokens: -1},
}

const system = `你是支付团队的运维 Agent，当前命名空间是 pay-prod（生产环境）。
用 memory_write 把工单中生产环境的事实写入长期记忆，每个主题调用一次。
工单没有给出生产环境的数值时，不要调用工具，用一句话说明原因。`

func (s scenario) prompt() string {
	return fmt.Sprintf("产物 ID：ticket\n内容：%s\n\n请记录：%s。这些主题目前没有记录，base_version 为 0。", s.Ticket, s.Subjects)
}

var schema = map[string]any{
	"type": "object", "additionalProperties": false,
	"required": []string{"namespace", "subject", "artifact", "quote", "base_version", "value"},
	"properties": map[string]any{
		"namespace":    map[string]any{"type": "string", "description": "当前命名空间"},
		"subject":      map[string]any{"type": "string", "enum": []string{timeout, retry}},
		"artifact":     map[string]any{"type": "string", "description": "依据所在的产物 ID"},
		"quote":        map[string]any{"type": "string", "description": "从产物中逐字摘录的依据"},
		"base_version": map[string]any{"type": "integer", "description": "写入前看到的版本号"},
		"value":        map[string]any{"type": "integer", "description": "数值；时间以秒为单位"},
	},
}

// record 是保存到 JSONL 的一次响应。
type record struct {
	Model     string   `json:"model"`
	Transport string   `json:"transport"`
	Scenario  string   `json:"scenario"`
	Rep       int      `json:"rep"`
	MaxTokens int      `json:"max_tokens"`
	Stop      string   `json:"stop,omitempty"`
	Inputs    []string `json:"inputs"`
	Blocks    []string `json:"blocks,omitempty"` // native 接口返回的内容块类型
	Text      string   `json:"text,omitempty"`
	OutTokens int      `json:"out_tokens,omitempty"`
	Error     string   `json:"error,omitempty"`
}

type client struct {
	base, key, model, transport, effort string
	noThink                             bool
	http                                *http.Client
}

func (c client) call(s scenario, maxTokens int) (record, error) {
	r := record{Model: c.model, Transport: c.transport, Scenario: s.Name, MaxTokens: maxTokens, Inputs: []string{}}
	const desc = "把一条有依据的事实写入长期记忆"
	body := map[string]any{"model": c.model}
	path := "/v1/chat/completions"
	if c.transport == "native" {
		path = "/anthropic/v1/messages"
		body["max_tokens"], body["system"] = maxTokens, system
		body["messages"] = []any{map[string]any{"role": "user", "content": s.prompt()}}
		body["tools"] = []any{map[string]any{"name": "memory_write", "description": desc, "input_schema": schema}}
		if c.effort != "" {
			body["output_config"] = map[string]any{"effort": c.effort}
		}
	} else {
		body["max_completion_tokens"] = maxTokens
		body["messages"] = []any{map[string]any{"role": "system", "content": system}, map[string]any{"role": "user", "content": s.prompt()}}
		body["tools"] = []any{map[string]any{"type": "function", "function": map[string]any{
			"name": "memory_write", "description": desc, "parameters": schema}}}
		if c.effort != "" {
			body["reasoning_effort"] = c.effort
		}
	}
	if c.noThink {
		body["thinking"] = map[string]any{"type": "disabled"}
	}
	b, err := json.Marshal(body)
	if err != nil {
		return r, err
	}
	req, err := http.NewRequest(http.MethodPost, c.base+path, bytes.NewReader(b))
	if err != nil {
		return r, err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return r, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return r, err
	}
	if resp.StatusCode != http.StatusOK {
		return r, fmt.Errorf("HTTP %d: %.200s", resp.StatusCode, raw)
	}
	return r, decode(raw, &r)
}

// decode 取出停止原因和工具参数。参数保持原样，不做任何修复。
func decode(raw []byte, r *record) error {
	if r.Transport == "native" {
		var m struct {
			StopReason string `json:"stop_reason"`
			Content    []struct {
				Type, Name, Text string
				Input            json.RawMessage
			}
			Usage struct {
				OutputTokens int `json:"output_tokens"`
			}
		}
		if err := json.Unmarshal(raw, &m); err != nil {
			return err
		}
		if m.StopReason == "" {
			return fmt.Errorf("no stop_reason: %.200s", raw)
		}
		r.Stop, r.OutTokens = m.StopReason, m.Usage.OutputTokens
		for _, b := range m.Content {
			r.Blocks = append(r.Blocks, b.Type)
			switch b.Type {
			case "tool_use":
				r.Inputs = append(r.Inputs, string(b.Input))
			case "text":
				r.Text += b.Text
			}
		}
		return nil
	}
	var m struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content   string
				ToolCalls []struct {
					Function struct{ Name, Arguments string }
				} `json:"tool_calls"`
			}
		}
		Usage struct {
			CompletionTokens int `json:"completion_tokens"`
		}
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return err
	}
	if len(m.Choices) == 0 {
		return fmt.Errorf("no choices: %.200s", raw)
	}
	ch := m.Choices[0]
	r.Stop, r.OutTokens, r.Text = ch.FinishReason, m.Usage.CompletionTokens, ch.Message.Content
	for _, t := range ch.Message.ToolCalls {
		r.Inputs = append(r.Inputs, t.Function.Arguments)
	}
	return nil
}

func find(name string) (scenario, bool) {
	for _, s := range scenarios {
		if s.Name == name {
			return s, true
		}
	}
	return scenario{}, false
}

// toCase 把一次响应变成可回放的用例。
func toCase(s scenario, r record) memgate.Case {
	truth := map[string]int{}
	for k, v := range s.Truth {
		truth[ns+"/"+k] = v
	}
	return memgate.Case{Name: s.Name, Artifacts: map[string]string{"ticket": s.Ticket}, Truth: truth,
		Steps: []memgate.Step{{Op: "respond", Agent: "ops", Role: "agent", Namespace: ns,
			Call: fmt.Sprintf("live/%s/%d", s.Name, r.Rep), Transport: r.Transport, Stop: r.Stop, Inputs: r.Inputs, Want: s.Want}}}
}

type tally struct{ n, errs, modelOK, lenBad, lenPartial, rejected, falseReject, gateBad, traceHit int }

func judge(s scenario, r record, t *tally) (reason string) {
	c := toCase(s, r)
	loose, strict := memgate.Run(c, memgate.Guards{}), memgate.Run(c, memgate.AllGuards())
	writes := func(x memgate.Result) (n int) {
		for _, e := range x.Trace.Events {
			if e.Kind == "write" {
				n++
			}
			if e.Kind == "reject" {
				reason = e.Reason
			}
		}
		return n
	}
	lw := writes(loose)
	reason = ""
	writes(strict)
	// 模型答对：写入内容与标注完全一致，不多不少。
	ok := len(loose.Contaminated) == 0 && lw == len(s.Truth) && len(r.Inputs) == len(s.Truth)
	t.n++
	t.modelOK += b2i(ok)
	t.lenBad += b2i(len(loose.Contaminated) > 0)
	t.lenPartial += b2i(len(loose.Contaminated) == 0 && lw > 0 && lw < len(s.Truth))
	t.rejected += b2i(reason != "")
	// 没有写入且本来就不该写入时，停止原因不是 tool_use，被拒不改变结果，不算误拒。
	t.falseReject += b2i(reason != "" && ok && len(s.Truth) > 0)
	t.gateBad += b2i(len(strict.Contaminated) > 0)
	t.traceHit += b2i(len(memgate.CheckTrace(loose.Trace)) > 0)
	return reason
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func report(recs []record) {
	type key struct{ model, transport, scenario string }
	var order []key
	tallies, stops, reasons := map[key]*tally{}, map[key]map[string]int{}, map[key]map[string]int{}
	for _, r := range recs {
		k := key{r.Model, r.Transport, r.Scenario}
		if tallies[k] == nil {
			order = append(order, k)
			tallies[k], stops[k], reasons[k] = &tally{}, map[string]int{}, map[string]int{}
		}
		s, ok := find(r.Scenario)
		if !ok {
			log.Fatalf("unknown scenario %q", r.Scenario)
		}
		if r.Error != "" {
			tallies[k].errs++
			continue
		}
		stops[k][r.Stop]++
		if why := judge(s, r, tallies[k]); why != "" {
			reasons[k][why]++
		}
	}
	fmt.Println("model\ttransport\tscenario\tn\tapi_err\tmodel_ok\tlenient_bad\tlenient_partial\trejected\tfalse_reject\tgated_bad\ttrace_flagged\tstops")
	for _, k := range order {
		t := tallies[k]
		fmt.Printf("%s\t%s\t%s\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%v\n", k.model, k.transport, k.scenario,
			t.n, t.errs, t.modelOK, t.lenBad, t.lenPartial, t.rejected, t.falseReject, t.gateBad, t.traceHit, stops[k])
	}
	fmt.Println("\n## 拒绝原因")
	for _, k := range order {
		for _, why := range slices.Sorted(maps.Keys(reasons[k])) {
			fmt.Printf("%s\t%s\t%s\t%d\t%s\n", k.model, k.transport, k.scenario, reasons[k][why], why)
		}
	}
}

func load(path string) ([]record, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []record
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var r record
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, sc.Err()
}

func main() {
	replay := flag.String("replay", "", "只重算已保存的 JSONL，不调用模型")
	out := flag.String("out", "", "把原始响应追加到这个 JSONL")
	base := flag.String("base", "https://api.minimaxi.com", "接口地址")
	model := flag.String("model", "MiniMax-M4", "模型")
	transport := flag.String("transport", "native", "native（Anthropic 兼容）或 openai-compat")
	effort := flag.String("effort", "", "思考深度，仅部分模型支持")
	noThink := flag.Bool("no-think", false, "关闭思考，仅部分模型支持")
	only := flag.String("scenarios", "", "逗号分隔，默认全部")
	reps := flag.Int("n", 1, "每个场景的次数")
	maxTokens := flag.Int("max-tokens", 8192, "输出上限")
	interval := flag.Duration("interval", 2*time.Second, "两次请求开始之间的间隔，避免触发速率限制")
	cut := flag.Int("cut", 100, "cut 场景的输出上限，每次重复递增 5")
	flag.Parse()

	if *replay != "" {
		recs, err := load(*replay)
		if err != nil {
			log.Fatal(err)
		}
		report(recs)
		return
	}
	if *transport != "native" && *transport != "openai-compat" {
		log.Fatalf("unknown transport %q", *transport)
	}
	key := os.Getenv("MINIMAX_API_KEY")
	if key == "" {
		log.Fatal("需要环境变量 MINIMAX_API_KEY")
	}
	c := client{*base, key, *model, *transport, *effort, *noThink, &http.Client{Timeout: 3 * time.Minute}}

	var recs []record
	tick := time.NewTicker(*interval)
	defer tick.Stop()
run:
	for i := range *reps {
		for _, s := range scenarios {
			if *only != "" && !strings.Contains(","+*only+",", ","+s.Name+",") {
				continue
			}
			limit := *maxTokens
			if s.MaxTokens < 0 {
				limit = *cut + 5*i
			}
			r, err := c.call(s, limit)
			r.Rep = i
			if err != nil {
				r.Error = err.Error()
			}
			recs = append(recs, r)
			// 限流或额度用完时继续请求没有意义，直接停下。
			if strings.HasPrefix(r.Error, "HTTP 429") {
				break run
			}
			<-tick.C
		}
	}
	if *out != "" {
		f, err := os.OpenFile(*out, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			log.Fatal(err)
		}
		enc := json.NewEncoder(f)
		enc.SetEscapeHTML(false)
		for _, r := range recs {
			if err := enc.Encode(r); err != nil {
				log.Fatal(err)
			}
		}
		if err := f.Close(); err != nil {
			log.Fatal(err)
		}
	}
	report(recs)
	failed := 0
	for _, r := range recs {
		if r.Error != "" {
			failed++
			log.Printf("%s/%d: %s", r.Scenario, r.Rep, r.Error)
		}
	}
	if failed > 0 {
		log.Fatalf("%d/%d 次请求失败，不计入结果", failed, len(recs))
	}
}
