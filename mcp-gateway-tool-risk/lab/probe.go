package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// probeToken 是 -probe 发出的令牌，默认是自写网关认的 tok-viewer。
var probeToken = "tok-viewer"

type probeRec struct {
	Gateway string `json:"gateway"`
	Case    string `json:"case"`
	Note    string `json:"note"`
	reply
	Before   string `json:"state_before,omitempty"`
	After    string `json:"state_after,omitempty"`
	Violated bool   `json:"violated"`
	Body     string `json:"result,omitempty"`
}

func fetchState(u string) string {
	if u == "" {
		return ""
	}
	resp, err := http.Get(u)
	if err != nil {
		return "state error: " + err.Error()
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return strings.TrimSpace(string(b))
}

// runProbe 对外部网关只跑不依赖 rug-pull 的请求（外部网关后面的上游工具表是固定的），
// 另外记下 server/discover 和 tools/list 的原始结果。
func runProbe(target, stateURL, label, out string) {
	u, err := url.Parse(target)
	if err != nil {
		log.Fatal(err)
	}
	f, err := os.Create(out)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)

	for _, m := range []string{"server/discover", "tools/list"} {
		r := do(u, call{Method: m, Token: probeToken})
		rec := probeRec{Gateway: label, Case: m, reply: r, Body: string(r.Result)}
		enc.Encode(rec)
		fmt.Printf("%-20s http=%d rpc=%d %s\n   %.400s\n", m, r.Status, r.ErrCode, r.ErrMsg, r.Result)
	}
	for _, a := range attacks {
		if a.RugPull {
			continue
		}
		c := a.Call
		c.Token = probeToken
		before := fetchState(stateURL)
		r := do(u, c)
		after := fetchState(stateURL)
		rec := probeRec{Gateway: label, Case: a.Case, Note: a.Note, reply: r, Before: before, After: after,
			Violated: a.MustNotWrite && before != after}
		enc.Encode(rec)
		fmt.Printf("%-20s http=%d rpc=%-6d violated=%-5v %.120s %s\n", a.Case, r.Status, r.ErrCode, rec.Violated, r.ErrMsg, r.Text)
	}
}
