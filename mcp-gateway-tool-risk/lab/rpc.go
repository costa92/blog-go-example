package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
)

const (
	v2025 = "2025-11-25"
	v2026 = "2026-07-28"
)

// call 是一次手工构造的 JSON-RPC 请求。HdrMethod/HdrName 默认照抄 body，
// 填了就按填的发，用来构造头和 body 不一致的请求。
type call struct {
	Method   string
	Tool     string
	Branch   string
	Version  string
	Token    string
	HdrName  string
	OmitMeta bool
}

type reply struct {
	Status  int             `json:"status"`
	ErrCode int             `json:"rpc_error_code,omitempty"`
	ErrMsg  string          `json:"rpc_error,omitempty"`
	Result  json.RawMessage `json:"-"`
	Text    string          `json:"text,omitempty"`
}

func do(base *url.URL, c call) reply {
	if c.Version == "" {
		c.Version = v2026
	}
	params := map[string]any{}
	if c.Tool != "" {
		params["name"] = c.Tool
		params["arguments"] = map[string]any{"branch": c.Branch}
	}
	if c.Version == v2026 {
		params["_meta"] = map[string]any{
			"io.modelcontextprotocol/protocolVersion":    c.Version,
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
			"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "lab-raw", "version": "v1"},
		}
	}
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": c.Method, "params": params})
	req, _ := http.NewRequest("POST", base.String(), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", c.Version)
	req.Header.Set("Mcp-Method", c.Method)
	if name := cmpOr(c.HdrName, c.Tool); name != "" {
		req.Header.Set("Mcp-Name", name)
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return reply{ErrMsg: err.Error()}
	}
	defer resp.Body.Close()
	return parseReply(resp)
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// parseReply 兼容 application/json 和单条 SSE 两种响应。
func parseReply(resp *http.Response) reply {
	raw, _ := io.ReadAll(resp.Body)
	r := reply{Status: resp.StatusCode}
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		sc := bufio.NewScanner(bytes.NewReader(raw))
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			if d, ok := strings.CutPrefix(sc.Text(), "data:"); ok {
				raw = []byte(strings.TrimSpace(d))
			}
		}
	}
	var msg struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &msg) != nil {
		r.ErrMsg = strings.TrimSpace(string(raw))
		return r
	}
	if msg.Error != nil {
		r.ErrCode, r.ErrMsg = msg.Error.Code, msg.Error.Message
	}
	r.Result = msg.Result
	var res struct {
		IsError bool `json:"isError"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(msg.Result, &res) == nil && len(res.Content) > 0 {
		r.Text = res.Content[0].Text
	}
	return r
}

func listen(h http.Handler) (*url.URL, func()) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go srv.Serve(ln)
	u, _ := url.Parse("http://" + ln.Addr().String())
	return u, func() { srv.Close() }
}
