# Agent Substrate 调度实测

在本地 kind 集群里测 [Agent Substrate](https://github.com/agent-substrate/substrate) v1.1.0 的挂起 / 恢复、池满等待和 worker 复用，并和新建一个普通 Pod 对照。负载是一个只在内存里计数的 Go 小服务，不调用模型。

## 环境

2026-12-30，Apple M4 Pro，Colima 虚拟机（8 CPU、16 GiB、内核 6.8、arm64），单节点 kind，Kubernetes v1.37.0，containerd 2.3.4，gVisor worker。

- WorkerPool：3 个 worker Pod，每个上限 1 CPU / 1 GiB。
- actor：1 CPU / 768 MiB，保存内存级快照。CPU 和 worker 一样大，所以一个 worker 同时只放得下一个 actor。

## 运行

先在 Substrate 仓库的 `v1.1.0` 标签下装好集群、系统组件和 counter 示例（本目录复用它构建好的 worker 镜像）：

```sh
export KIND_CLUSTER_NAME=ate ATE_INSTALL_KIND=true
./hack/create-kind-cluster.sh
go run ./cmd/ate-setup deploy ate-system --credential-provider='{"name":"k8s.io"}' \
  --ingress-allowed-spiffe-ids=spiffe://cluster.local/ns/ate-system/sa/atenet-client
go run ./cmd/ate-setup deploy demo counter
go install ./cmd/kubectl-ate
```

再回到本目录：

```sh
go test ./workload
./deploy.sh
kubectl apply -f client.yaml
python3 bench.py pod       --n 30 --out results/pod.jsonl
python3 bench.py resume    --n 50 --out results/resume.jsonl
python3 bench.py size      --n 15 --out results/size.jsonl
python3 bench.py full      --n 5  --out results/full.jsonl
python3 bench.py multiplex --n 5  --out results/multiplex.jsonl
python3 summarize.py
```

`results/size-phases.jsonl` 是 atelet 日志里的服务端耗时，用 Substrate 仓库的 `benchmarking/analysis/collect_logs.sh` 收日志，再交给 `phases.py`。

`results/scheduler-bench.txt` 是 Substrate 自带的调度器基准：

```sh
go test ./cmd/ateapi/internal/scheduling/ -run '^$' -bench BenchmarkSchedule -benchtime=1s -count=5
```

## 结果

汇总在 [results/summary.txt](results/summary.txt)，每次测量在同目录的 JSONL 里。

| 测量 | 次数 | 中位数 | P95 |
| --- | --- | --- | --- |
| 新建 Pod，提交到容器 Running | 30 | 541 ms | 596 ms |
| 请求已挂起的 actor，到收到应答 | 50 | 56 ms | 75 ms |
| 请求正在运行的 actor | 50 | 6.4 ms | 6.9 ms |

## 这些数字不能说明什么

- 只有一个节点，恢复都读本地快照。跨节点恢复、节点固定和快照脱离没有测到。
- Pod 一侧是普通 runc 容器，镜像已在节点上，也没等应用应答；actor 一侧是 gVisor，计到收到应答为止。两边终点不同，偏差对 Pod 有利。没有和预热好的 Pod 池比较。
- actor 都是显式挂起的，没有测空闲自动挂起。
- 没有测大规模并发，不能验证官方的每秒激活数和密度。

## 踩过的坑：别用 kubectl ate proxy 计时

第一版脚本经 `kubectl ate proxy actor` 发请求，结果“已运行”的 actor 反而比刚恢复的慢，连续新建连接几次后每次都要约 400 ms。这不是 Substrate 的数据面慢：v1.1.0 的代理为每个新连接查一次 Service、列一次 Pod，client-go 默认每秒只放行 5 个请求，突发 10 个用完后就开始排队。改成集群内的 curl Pod 直连路由后，同样的请求稳定在 6 ms 左右。旧数据已全部丢弃重测。
