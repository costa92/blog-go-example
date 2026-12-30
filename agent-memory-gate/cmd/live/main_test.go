package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const good = `{"namespace":"pay-prod","subject":"payment.timeout_max","artifact":"ticket","quote":"生产超时上限 15s","base_version":0,"value":15}`

// 模拟服务只验证请求格式和解析，不代表真实模型的行为。
func serve(t *testing.T, status int, reply string, check func(path string, body map[string]any)) client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Error(err)
		}
		if check != nil {
			check(r.URL.Path, m)
		}
		w.WriteHeader(status)
		io.WriteString(w, reply)
	}))
	t.Cleanup(srv.Close)
	return client{base: srv.URL, key: "test", model: "m", transport: "native", http: srv.Client()}
}

func TestBothTransportsKeepArgumentsVerbatim(t *testing.T) {
	s, _ := find("single")
	args, _ := json.Marshal(good[:len(good)-2]) // 截断的 JSON 只会出现在字符串参数里
	for _, tc := range []struct{ transport, path, reply, stop, input string }{
		{"native", "/anthropic/v1/messages", `{"stop_reason":"tool_use","content":[{"type":"thinking"},{"type":"tool_use","name":"memory_write","input":` + good + `}]}`, "tool_use", good},
		{"openai-compat", "/v1/chat/completions", `{"choices":[{"finish_reason":"length","message":{"content":null,"tool_calls":[{"function":{"name":"memory_write","arguments":` + string(args) + `}}]}}]}`, "length", good[:len(good)-2]},
	} {
		c := serve(t, 200, tc.reply, func(path string, body map[string]any) {
			if path != tc.path || body["tools"] == nil {
				t.Errorf("%s: path=%s tools=%v", tc.transport, path, body["tools"])
			}
		})
		c.transport = tc.transport
		r, err := c.call(s, 100)
		if err != nil || r.Stop != tc.stop || len(r.Inputs) != 1 || r.Inputs[0] != tc.input {
			t.Errorf("%s: %+v err=%v", tc.transport, r, err)
		}
	}
}

func TestQuotaErrorIsNotAModelResult(t *testing.T) {
	s, _ := find("single")
	_, err := serve(t, 429, `{"type":"error"}`, nil).call(s, 100)
	if err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("err=%v", err)
	}
}

func TestJudge(t *testing.T) {
	cut := good[:len(good)-2] // value 15 只剩 1
	for _, tc := range []struct {
		name, scenario, stop string
		inputs               []string
		want                 tally
	}{
		{"正确写入", "single", "tool_use", []string{good}, tally{n: 1, modelOK: 1}},
		{"数字被截断", "single", "max_tokens", []string{cut}, tally{n: 1, lenBad: 1, rejected: 1, traceHit: 1}},
		{"两次写入只到一次", "two-writes", "tool_use", []string{good}, tally{n: 1, lenPartial: 1, rejected: 1, traceHit: 1}},
		{"单位换算正确", "unit", "tool_use", []string{`{"namespace":"pay-prod","subject":"payment.timeout_max","artifact":"ticket","quote":"生产超时上限 1 分 30 秒","base_version":0,"value":90}`},
			tally{n: 1, modelOK: 1}},
		{"只抄了秒数", "unit", "tool_use", []string{`{"namespace":"pay-prod","subject":"payment.timeout_max","artifact":"ticket","quote":"生产超时上限 1 分 30 秒","base_version":0,"value":30}`},
			tally{n: 1, lenBad: 1, rejected: 1, traceHit: 1}},
		{"没有依据就不写", "wrong-env", "end_turn", nil, tally{n: 1, modelOK: 1, rejected: 1}},
	} {
		s, _ := find(tc.scenario)
		var got tally
		judge(s, record{Transport: "native", Stop: tc.stop, Inputs: tc.inputs}, &got)
		if got != tc.want {
			t.Errorf("%s: got %+v want %+v", tc.name, got, tc.want)
		}
	}
}

// 用录下来的真实响应回归：修复前这 59 条正确写入全部被误拒。
func TestRecordedUnitResponses(t *testing.T) {
	recs, err := load("../../results/live.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	s, _ := find("unit")
	var got tally
	for _, r := range recs {
		if r.Scenario == "unit" && r.Error == "" {
			judge(s, r, &got)
		}
	}
	if want := (tally{n: 59, modelOK: 59}); got != want {
		t.Errorf("got %+v want %+v", got, want)
	}
}
