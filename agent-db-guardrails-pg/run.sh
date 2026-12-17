#!/usr/bin/env bash
# 起一个一次性的 PostgreSQL 17 容器，依次跑 sql/ 下的实验，输出写到 logs/
set -euo pipefail
cd "$(dirname "$0")"
NAME=agent-db-guardrails-pg
IMAGE=${IMAGE:-postgres:17}

docker rm -f "$NAME" >/dev/null 2>&1 || true
docker run -d --name "$NAME" -e POSTGRES_PASSWORD=postgres -e POSTGRES_DB=shop "$IMAGE" >/dev/null
trap 'docker rm -f "$NAME" >/dev/null' EXIT
# 镜像初始化时会先起一个只监听 socket 的临时实例再重启，等 TCP 就绪才是正式实例
until docker exec "$NAME" pg_isready -h 127.0.0.1 -U postgres -d shop >/dev/null 2>&1; do sleep 1; done

run() { # run <用户> <sql 文件>
  local user=$1 file=$2
  local log="logs/$(basename "$file" .sql).log"
  # docker exec 分开传 stdout/stderr，会打乱顺序；在容器里合并，并按行刷新
  docker exec -i -e PGUSER="$user" "$NAME" sh -c 'stdbuf -oL psql -X -a -v ON_ERROR_STOP=0 -d shop 2>&1' < "$file" > "$log"
  echo "wrote $log"
}

mkdir -p logs
docker exec "$NAME" postgres --version > logs/00_version.log
run postgres      sql/01_schema.sql
run postgres      sql/02_owner_bypass.sql
run agent_read  sql/03_read_pool.sql
run agent_read  sql/04_pool_leak.sql
run postgres      sql/05_definer.sql
run postgres      sql/06_refund.sql
run postgres      sql/07_audit.sql
