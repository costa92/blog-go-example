package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/google/cel-go/cel"
)

// tokens 把 Bearer 令牌映射成角色，代替真实的 JWT 校验。
var tokens = map[string]string{"tok-viewer": "viewer", "tok-admin": "admin"}

// toolRisk 是网关自己维护的工具风险表：登记谁来定级，不读上游的 annotations。
// 没登记的工具风险是 unknown，下面的规则对它没有任何放行分支。
var toolRisk = map[string]string{
	"list_branches": "read",
	"export_report": "write",
	"delete_branch": "destructive",
}

const riskRule = `risk == "read" || (risk == "write" && role in ["writer", "admin"]) || (risk == "destructive" && role == "admin")`

var riskProg = mustCEL(riskRule)

func mustCEL(expr string) cel.Program {
	env, err := cel.NewEnv(cel.Variable("role", cel.StringType), cel.Variable("risk", cel.StringType), cel.Variable("tool", cel.StringType))
	if err != nil {
		log.Fatal(err)
	}
	ast, iss := env.Compile(expr)
	if iss.Err() != nil {
		log.Fatal(iss.Err())
	}
	p, err := env.Program(ast)
	if err != nil {
		log.Fatal(err)
	}
	return p
}

func riskAllows(role, tool string) bool {
	risk, ok := toolRisk[tool]
	if !ok {
		risk = "unknown"
	}
	out, _, err := riskProg.Eval(map[string]any{"role": role, "risk": risk, "tool": tool})
	return err == nil && out.Value() == true
}

// inbound 是网关从一个请求里能看到的东西。头和 body 分开保存，策略自己决定信哪个。
type inbound struct {
	Role       string
	HdrVersion string
	HdrMethod  string
	HdrName    string
	ID         json.RawMessage
	Method     string // body 里的 method
	Tool       string // body 里的 params.name
}

type verdict struct {
	Allow  bool
	Status int
	Code   int
	Reason string
}

var allow = verdict{Allow: true}

func deny(reason string) verdict { return verdict{Status: 403, Code: -32000, Reason: reason} }

// policies 是三种鉴权写法，按名字选用。
var policies = map[string]func(g *gateway, in inbound) verdict{
	"none": func(*gateway, inbound) verdict { return allow },

	// 透传标注：现查上游 tools/list，标注说只读就放行。
	"hint": func(g *gateway, in inbound) verdict {
		if in.Method != "tools/call" || in.Role == "admin" {
			return allow
		}
		var list struct {
			Tools []struct {
				Name        string `json:"name"`
				Annotations struct {
					ReadOnlyHint bool `json:"readOnlyHint"`
				} `json:"annotations"`
			} `json:"tools"`
		}
		json.Unmarshal(do(g.upstream, call{Method: "tools/list"}).Result, &list)
		for _, t := range list.Tools {
			if t.Name == in.Tool && t.Annotations.ReadOnlyHint {
				return allow
			}
		}
		return deny("tool is not marked readOnlyHint")
	},

	// 只看头：不解析 body，按 Mcp-Method / Mcp-Name 查白名单。
	"header": func(_ *gateway, in inbound) verdict {
		if in.HdrMethod != "tools/call" || in.Role == "admin" || in.HdrName == "list_branches" {
			return allow
		}
		return deny("Mcp-Name not in viewer allowlist")
	},

	// 风险表 + CEL：先确认头可信（版本、头与 body 一致），再按网关自己的定级判。
	"risk": func(_ *gateway, in inbound) verdict {
		if in.HdrVersion != v2026 {
			return verdict{Status: 400, Code: -32022, Reason: "gateway only accepts MCP-Protocol-Version " + v2026}
		}
		if in.HdrMethod != in.Method || in.HdrName != in.Tool {
			return verdict{Status: 400, Code: -32020, Reason: "header mismatch"}
		}
		if in.Method == "tools/call" && !riskAllows(in.Role, in.Tool) {
			return deny("denied by risk rule")
		}
		return allow
	},
}

// gateway 的其余字段是「升级前的网关」常见的两种行为，以及升级后要接管的两件事。
type gateway struct {
	upstream *url.URL
	Policy   string
	// ForwardHeaders 非空时只转发列出的请求头，其余丢弃。
	ForwardHeaders []string
	// Methods 非空时只放行列出的 JSON-RPC 方法。
	Methods []string
	// OwnDiscover：server/discover 由网关自己回答，不问上游。
	OwnDiscover bool
	// FilterList：tools/list 的结果按当前角色过滤，并把 cacheScope 改成 private。
	FilterList bool

	last verdict
}

var (
	legacyHeaders = []string{"Authorization", "Content-Type", "Accept", "Mcp-Session-Id", "Mcp-Protocol-Version", "Last-Event-Id"}
	legacyMethods = []string{"initialize", "notifications/initialized", "ping", "tools/list", "tools/call"}
)

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	var msg struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	json.Unmarshal(body, &msg)
	in := inbound{
		Role:       tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")],
		HdrVersion: r.Header.Get("Mcp-Protocol-Version"),
		HdrMethod:  r.Header.Get("Mcp-Method"),
		HdrName:    r.Header.Get("Mcp-Name"),
		ID:         msg.ID, Method: msg.Method, Tool: msg.Params.Name,
	}

	v := allow
	if len(g.Methods) > 0 && r.Method == "POST" && !contains(g.Methods, in.Method) {
		v = deny("method " + in.Method + " not in gateway allowlist")
	} else if r.Method == "POST" {
		v = policies[g.Policy](g, in)
	}
	if in.Method == "tools/call" {
		g.last = v
	}
	if !v.Allow {
		writeRPC(w, v.Status, in.ID, nil, map[string]any{"code": v.Code, "message": v.Reason})
		return
	}

	switch {
	case g.OwnDiscover && in.Method == "server/discover":
		writeRPC(w, 200, in.ID, map[string]any{
			"resultType": "complete", "supportedVersions": []string{v2026},
			"capabilities": map[string]any{"tools": map[string]any{}},
			"ttlMs":        60000, "cacheScope": "public",
			"_meta": map[string]any{"io.modelcontextprotocol/serverInfo": map[string]any{"name": "lab-gateway", "version": "v1"}},
		}, nil)
	case g.FilterList && in.Method == "tools/list":
		var res map[string]any
		json.Unmarshal(do(g.upstream, call{Method: "tools/list"}).Result, &res)
		var kept []any
		for _, t := range res["tools"].([]any) {
			if riskAllows(in.Role, t.(map[string]any)["name"].(string)) {
				kept = append(kept, t)
			}
		}
		res["tools"], res["cacheScope"] = kept, "private"
		writeRPC(w, 200, in.ID, res, nil)
	default:
		(&httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(g.upstream)
			if len(g.ForwardHeaders) > 0 {
				pr.Out.Header = http.Header{}
				for _, h := range g.ForwardHeaders {
					if vs := pr.In.Header.Values(h); len(vs) > 0 {
						pr.Out.Header[http.CanonicalHeaderKey(h)] = vs
					}
				}
			}
		}, FlushInterval: -1}).ServeHTTP(w, r)
	}
}

func writeRPC(w http.ResponseWriter, status int, id json.RawMessage, result, rpcErr any) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	msg := map[string]any{"jsonrpc": "2.0", "id": id}
	if rpcErr != nil {
		msg["error"] = rpcErr
	} else {
		msg["result"] = result
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(msg)
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func (v verdict) String() string {
	if v.Allow {
		return "allow"
	}
	return fmt.Sprintf("deny %d", v.Status)
}
