#!/usr/bin/env bash
# 构建负载镜像并部署 WorkerPool、atespace 和 ActorTemplate。
# 前提：按 README 装好 Substrate 和 counter 示例（复用它构建好的 worker 镜像）。
set -euo pipefail
cd "$(dirname "$0")"
REG="${REG:-localhost:5001}"
ARCH="$(docker info --format '{{.Architecture}}' | sed 's/aarch64/arm64/;s/x86_64/amd64/')"

CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build -o workload/workload ./workload
docker build -q -t "$REG/agent-workload:v1" workload >/dev/null
docker push -q "$REG/agent-workload:v1" >/dev/null
rm workload/workload
WORKLOAD_IMAGE="$(docker inspect -f '{{index .RepoDigests 0}}' "$REG/agent-workload:v1")"
WORKER_IMAGE="$(kubectl -n ate-demo-counter get workerpool counter -o jsonpath='{.spec.workerImage}')"
export WORKLOAD_IMAGE WORKER_IMAGE
echo "$WORKLOAD_IMAGE" > .workload-image

perl -pe 's/\$\{(\w+)\}/$ENV{$1}/g' pool.yaml | kubectl apply -f -
kubectl -n agent-demo wait --for=create deploy --all --timeout=60s
kubectl -n agent-demo rollout status deploy --timeout=120s
kubectl ate create atespace agent-demo
perl -pe 's/\$\{(\w+)\}/$ENV{$1}/g' template.yaml | kubectl ate create actor-template -f -
# golden snapshot 建好之后，新 actor 才能直接从快照起步。
until kubectl ate get actor-template agent -a agent-demo -o json 2>/dev/null |
  python3 -c 'import json,sys; sys.exit(not json.load(sys.stdin).get("status", {}).get("goldenSnapshotStatus", {}).get("goldenTag"))'; do sleep 1; done
