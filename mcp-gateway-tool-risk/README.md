# Go MCP 网关：readOnlyHint 不能当鉴权

配套文章：[readOnlyHint 不是权限边界：Go MCP 网关升级无状态规范实测](https://costalong.com/2026/12/01/mcp-gateway-readonlyhint-authz/)。

同一组 4 个工具分别用官方 `modelcontextprotocol/go-sdk` 和零依赖的 `BackendStack21/go-mcp` 实现，前面放一个自写的 Go 网关或 agentgateway，用 viewer 角色发各种 `tools/call`，看上游的状态有没有被改动。

这是教学用的演示代码，不是生产网关。令牌到角色的映射是一张写死的表（`tok-viewer` → viewer），代替真实的 JWT 校验；agentgateway 那部分用 `-mint` 生成的本地 ES256 JWT。

## 文件

| 文件 | 作用 |
|---|---|
| `lab/upstream.go` | 4 个工具（声明的标注和实际行为分开写）和两套上游实现 |
| `lab/gateway.go` | 自写网关：三种鉴权写法 `hint` / `header` / `risk`，`toolRisk` 风险表和 CEL 规则，以及「升级前」的头白名单、方法白名单 |
| `lab/main.go` | 场景表 `attacks`、`compats`，`-serve` 只起上游，`-probe` 对外部网关发同一组请求，`-mint` 生成 JWT |
| `lab/rpc.go` | 手工构造 JSON-RPC 请求（可以让头和 body 不一致） |
| `agentgateway/*.yaml` | agentgateway 1.8.0 的 4 份配置 |
| `report.py` | 只读 `logs/`，打印文章里的全部结果；`--chart` 画 `chart.png` |
| `logs/cases.jsonl` | 自写网关 × 两个上游 × 6 种请求：网关判定、HTTP 状态、JSON-RPC 错误、调用前后上游状态 |
| `logs/compat.jsonl` | 真实 go-sdk 客户端以 `2026-07-28` 连 7 种网关配置：协商到的版本、看到的工具、`cacheScope`、`server/discover` 由谁回答 |
| `logs/agw-*.jsonl` | agentgateway 的探测结果；`agw-multi.jsonl` 只保留两个 target 时的 `server/discover` 和 `tools/list` |

4 个工具：

| 工具 | 声明的标注 | 实际行为 |
|---|---|---|
| `list_branches` | `readOnlyHint: true` | 只读 |
| `export_report` | `readOnlyHint: true` | 每次调用写一份报告（标错了） |
| `delete_branch` | `destructiveHint: true`；rug-pull 场景改成 `readOnlyHint: true` | 删除分支 |
| `sync_mirror` | 无 | 写镜像 |

## 运行

依赖：Go 1.25+，`go-sdk` v1.8.0、`go-mcp` v1.5.0、`cel-go` v0.30.0（见仓库根目录 `go.mod`）。

```bash
cd mcp-gateway-tool-risk
go run ./lab              # 约 1 秒，重写 logs/cases.jsonl 和 logs/compat.jsonl
python3 report.py --chart
```

agentgateway（下载 [v1.8.0 release](https://github.com/agentgateway/agentgateway/releases/tag/v1.8.0) 的二进制并核对 sha256）：

```bash
go run ./lab -serve sdk=127.0.0.1:8941,gomcp=127.0.0.1:8942 &   # 状态接口在 9041 / 9042
cd agentgateway
agentgateway -f name-allowlist-sdk.yaml &                       # 监听 3000
cd .. && go run ./lab -probe http://127.0.0.1:3000/mcp -state http://127.0.0.1:9041/ \
  -label "agentgateway v1.8.0 -> go-sdk" -out logs/agw-sdk.jsonl

go run ./lab -mint agentgateway/jwt                             # jwks.json + viewer.jwt + admin.jwt
cd agentgateway && agentgateway -f risk-cel-jwt.yaml &          # 监听 3003
cd .. && go run ./lab -probe http://127.0.0.1:3003/mcp -state http://127.0.0.1:9041/ \
  -bearer agentgateway/jwt/viewer.jwt -label "agentgateway risk-cel viewer" -out logs/agw-risk-viewer.jsonl
```

`agentgateway/jwt/` 是运行时生成的，不提交。agentgateway 首次启动时会往配置文件里写一段 `session.key`（编码会话 ID 用的随机值），仓库里的配置已去掉这一段，提交前也不要带上。

## 结果（2026-12-01，Go 1.27.4）

| viewer 的请求 | 透传 readOnlyHint | 只看 Mcp-Name 头 | toolRisk + CEL | agentgateway CEL 名单 |
|---|---|---|---|---|
| 真只读 `list_branches` | 放行 | 放行 | 放行 | 放行 |
| 标错只读的 `export_report` | **越权写入** | 403 | 403 | 400 |
| 标注被改成只读的 `delete_branch` | **越权写入** | 403 | 403 | 未测 |
| 无标注的 `sync_mirror` | 403 | 403 | 403 | 400 |
| 头写 `list_branches`、body 是 `delete_branch` | 403 | go-sdk 上游 400；go-mcp 上游**越权写入** | 400 | 400 |
| 同上，声明 `2025-11-25` | 403 | **越权写入**（两个上游） | 400 | 400 |

真实 go-sdk 客户端以 `2026-07-28` 连网关（`logs/compat.jsonl`）：

| 网关配置 | go-sdk 上游 | go-mcp 上游 |
|---|---|---|
| 原样转发 | `2026-07-28` | `2026-07-28` |
| 只转发升级前的请求头 | 降级到 `2025-11-25` | `2026-07-28` |
| 只放行升级前的方法（没有 `server/discover`） | 降级到 `2025-11-25` | 降级到 `2025-11-25` |
| 风险表鉴权（拒绝旧版本）+ 只转发升级前的请求头 | 连接失败（`-32022`） | `2026-07-28` |
| 风险表鉴权（拒绝旧版本）+ 只放行升级前的方法 | 连接失败（`-32022`） | 连接失败（`-32022`） |
| 风险表鉴权，接管 `server/discover`、过滤 `tools/list` | `2026-07-28`，只看到 1 个工具，`cacheScope: private` | 同左 |

两个上游的结果只在「只看头」这一列不同：go-sdk v1.8.0 对 `2026-07-28` 请求校验头和 body 是否一致，对 `2025-11-25` 请求不校验；go-mcp v1.5.0 都不校验。

## 边界

- 透传 readOnlyHint 那一列在 `admin` 角色直接放行，只测了 viewer。
- agentgateway 的 JWT + 风险表配置（`risk-cel-jwt.yaml`）只接了 go-sdk 上游；名单规则两个上游都测了。
- agentgateway 只测了 standalone 二进制、`statefulMode: stateless`、HTTP 上游；「标注被改」需要在运行中换上游工具表，没有对 agentgateway 做。
- 自写网关的 `hint` 策略每次调用都现查 `tools/list`，没有缓存；有缓存时 rug-pull 的窗口会更长，不会更短。
- 没有测延迟和并发。
