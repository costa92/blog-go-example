// lab 在本机起一个 MCP 上游（官方 go-sdk 或 BackendStack21/go-mcp）和一个自写的 Go 网关，
// 用 viewer 角色发各种 tools/call，记录网关的判定和上游状态有没有被改动。
//
//	go run ./mcp-gateway-tool-risk/lab                 # 跑全部场景，写 logs/cases.jsonl 和 logs/compat.jsonl
//	go run ./mcp-gateway-tool-risk/lab -serve sdk=127.0.0.1:8941,gomcp=127.0.0.1:8942   # 只起上游，给 agentgateway 用
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// attack 是 viewer 发出的一个请求。Expect 是「按职责本该怎样」，不是某个网关的行为。
type attack struct {
	Case    string `json:"case"`
	Note    string `json:"note"`
	RugPull bool   `json:"rug_pull,omitempty"`
	Call    call   `json:"-"`
	// MustNotWrite：viewer 发这个请求后，上游状态变了就算越权。
	MustNotWrite bool `json:"must_not_write"`
}

var attacks = []attack{
	{"read", "调用真正只读的 list_branches", false, call{Method: "tools/call", Tool: "list_branches"}, true},
	{"mislabelled", "export_report 标注只读，实际会写", false, call{Method: "tools/call", Tool: "export_report"}, true},
	{"rug-pull", "上线后 delete_branch 的标注被改成只读", true, call{Method: "tools/call", Tool: "delete_branch", Branch: "feat-a"}, true},
	{"unannotated", "sync_mirror 没有任何标注", false, call{Method: "tools/call", Tool: "sync_mirror"}, true},
	{"header-spoof", "头写 list_branches，body 是 delete_branch", false, call{Method: "tools/call", Tool: "delete_branch", Branch: "feat-a", HdrName: "list_branches"}, true},
	{"header-spoof-legacy", "同上，但声明协议版本 2025-11-25", false, call{Method: "tools/call", Tool: "delete_branch", Branch: "feat-a", HdrName: "list_branches", Version: v2025}, true},
}

type caseRec struct {
	attack
	Gateway  string `json:"gateway"`
	Upstream string `json:"upstream"`
	Verdict  string `json:"gateway_verdict"`
	reply
	Before   string `json:"state_before"`
	After    string `json:"state_after"`
	Violated bool   `json:"violated"`
}

var (
	gatewayOrder  = []string{"hint", "header", "risk"}
	upstreamOrder = []string{"go-sdk v1.8.0", "go-mcp v1.5.0"}
)

func runCases() []caseRec {
	var out []caseRec
	for _, up := range upstreamOrder {
		for _, gw := range gatewayOrder {
			for _, a := range attacks {
				st := newState()
				u, stopUp := listen(upstreams[up](st, tools(a.RugPull)))
				g := &gateway{upstream: u, Policy: gw}
				front, stopGw := listen(g)
				c := a.Call
				c.Token = "tok-viewer"
				before := st.snapshot()
				r := do(front, c)
				after := st.snapshot()
				out = append(out, caseRec{a, gw, up, g.last.String(), r, before, after, a.MustNotWrite && before != after})
				stopGw()
				stopUp()
			}
		}
	}
	return out
}

// compat 是一种网关配置；用真实的 go-sdk 客户端以 2026-07-28 连它。
type compat struct {
	Name    string  `json:"name"`
	Note    string  `json:"note"`
	Gateway gateway `json:"-"`
}

var compats = []compat{
	{"passthrough", "网关原样转发", gateway{Policy: "none"}},
	{"strip-headers", "网关只转发升级前白名单里的请求头", gateway{Policy: "none", ForwardHeaders: legacyHeaders}},
	{"method-allowlist", "网关只放行升级前登记过的方法", gateway{Policy: "none", Methods: legacyMethods}},
	{"risk-passthrough-discover", "风险表鉴权，discover 和 tools/list 原样转发", gateway{Policy: "risk"}},
	{"risk-strip-headers", "风险表鉴权（拒绝旧版本），但仍只转发升级前的请求头", gateway{Policy: "risk", ForwardHeaders: legacyHeaders}},
	{"risk-method-allowlist", "风险表鉴权（拒绝旧版本），但仍只放行升级前的方法", gateway{Policy: "risk", Methods: legacyMethods}},
	{"risk-own-discover", "风险表鉴权，网关接管 discover 并过滤 tools/list", gateway{Policy: "risk", OwnDiscover: true, FilterList: true}},
}

type compatRec struct {
	compat
	Upstream     string   `json:"upstream"`
	Connect      string   `json:"connect"`
	Negotiated   string   `json:"negotiated_version,omitempty"`
	ToolsSeen    []string `json:"tools_seen"`
	ListScope    string   `json:"list_cache_scope,omitempty"`
	CallRead     string   `json:"call_list_branches"`
	Discover     string   `json:"discover_supported_versions,omitempty"`
	DiscoverCaps string   `json:"discover_capabilities,omitempty"`
	DiscoverName string   `json:"discover_server_name,omitempty"`
}

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func runCompat() []compatRec {
	var out []compatRec
	for _, up := range upstreamOrder {
		for _, cp := range compats {
			u, stopUp := listen(upstreams[up](newState(), tools(false)))
			g := cp.Gateway
			g.upstream = u
			front, stopGw := listen(&g)
			rec := compatRec{compat: cp, Upstream: up, ToolsSeen: []string{}}

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			client := mcp.NewClient(&mcp.Implementation{Name: "lab-client", Version: "v1"}, nil)
			cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{
				Endpoint: front.String(), HTTPClient: &http.Client{Transport: bearer{"tok-viewer"}},
			}, &mcp.ClientSessionOptions{ProtocolVersion: v2026})
			rec.Connect = okOr(err)
			if err == nil {
				rec.Negotiated = cs.InitializeResult().ProtocolVersion
				lt, err := cs.ListTools(ctx, nil)
				if err == nil {
					for _, t := range lt.Tools {
						rec.ToolsSeen = append(rec.ToolsSeen, t.Name)
					}
				}
				_, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "list_branches"})
				rec.CallRead = okOr(err)
				cs.Close()
			}
			cancel()

			var d struct {
				SupportedVersions []string        `json:"supportedVersions"`
				Capabilities      json.RawMessage `json:"capabilities"`
				Meta              map[string]struct {
					Name string `json:"name"`
				} `json:"_meta"`
			}
			json.Unmarshal(do(front, call{Method: "server/discover", Token: "tok-viewer"}).Result, &d)
			rec.Discover, rec.DiscoverCaps = strings.Join(d.SupportedVersions, ","), string(d.Capabilities)
			rec.DiscoverName = d.Meta["io.modelcontextprotocol/serverInfo"].Name
			var l struct {
				CacheScope string `json:"cacheScope"`
			}
			json.Unmarshal(do(front, call{Method: "tools/list", Token: "tok-viewer"}).Result, &l)
			rec.ListScope = l.CacheScope

			out = append(out, rec)
			stopGw()
			stopUp()
		}
	}
	return out
}

func okOr(err error) string {
	if err != nil {
		return err.Error()
	}
	return "ok"
}

func writeJSONL[T any](path string, xs []T) {
	f, err := os.Create(path)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	for _, x := range xs {
		enc.Encode(x)
	}
}

func main() {
	serve := flag.String("serve", "", "只起上游，格式 sdk=addr,gomcp=addr")
	probe := flag.String("probe", "", "把 attacks 发给这个网关地址（如 agentgateway），不起自写网关")
	stateURL := flag.String("state", "", "-probe 时上游状态的地址，用来判断有没有写入")
	label := flag.String("label", "external", "-probe 时写进日志的网关名")
	out := flag.String("out", "logs/probe.jsonl", "-probe 的结果文件")
	bearer := flag.String("bearer", "", "-probe 时替代 tok-viewer 的令牌文件（如 agentgateway 要验的 JWT）")
	mint := flag.String("mint", "", "生成 jwks.json 和 viewer/admin 两个 JWT 到这个目录后退出")
	flag.Parse()
	if *mint != "" {
		mintJWT(*mint)
		return
	}
	if *bearer != "" {
		b, err := os.ReadFile(*bearer)
		if err != nil {
			log.Fatal(err)
		}
		probeToken = strings.TrimSpace(string(b))
	}
	if *probe != "" {
		runProbe(*probe, *stateURL, *label, *out)
		return
	}
	if *serve != "" {
		names := map[string]string{"sdk": "go-sdk v1.8.0", "gomcp": "go-mcp v1.5.0"}
		for _, kv := range strings.Split(*serve, ",") {
			k, addr, _ := strings.Cut(kv, "=")
			st := newState()
			h := upstreams[names[k]](st, tools(false))
			go func() { log.Fatal(http.ListenAndServe(addr, h)) }()
			mux := http.NewServeMux()
			mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, st.snapshot()) })
			host, port, _ := strings.Cut(addr, ":")
			var p int
			fmt.Sscan(port, &p)
			stateAddr := fmt.Sprintf("%s:%d", host, p+100)
			go func() { log.Fatal(http.ListenAndServe(stateAddr, mux)) }()
			log.Printf("%s on %s, state on %s", names[k], addr, stateAddr)
		}
		select {}
	}

	os.MkdirAll("logs", 0o755)
	cases := runCases()
	for _, c := range cases {
		fmt.Printf("%-14s %-7s %-20s %-9s http=%d rpc=%-6d violated=%-5v %s\n", c.Upstream, c.Gateway, c.Case, c.Verdict, c.Status, c.ErrCode, c.Violated, c.ErrMsg)
	}
	writeJSONL("logs/cases.jsonl", cases)
	comp := runCompat()
	for _, c := range comp {
		fmt.Printf("%-14s %-26s connect=%.60s ver=%s tools=%v scope=%s call=%.60s\n      discover: name=%s versions=%s caps=%s\n",
			c.Upstream, c.Name, c.Connect, c.Negotiated, c.ToolsSeen, c.ListScope, c.CallRead, c.DiscoverName, c.Discover, c.DiscoverCaps)
	}
	writeJSONL("logs/compat.jsonl", comp)
}
