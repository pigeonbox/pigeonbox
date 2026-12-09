#!/usr/bin/env bash
# 限流热更真机探针（2026-12-09）——验 core#275 的「桶托管只建一次 + 速率随请求热更」
# 与 core 的「InitDefaultRateLimiter 复用既有实例」修复（同日）。
#
# 验三件事：
#   A) 改**无关**档位（login_qps）不得重置 global 桶已用额度
#      ——旧实现每次 UpdateConfig 全量重建桶 ⇒ 全体客户端被重发满额突发
#   B) 改**相关**档位（global burst）下一条请求即按新额度判
#   C) 限流本身在真服务上真的生效（改动前的双实例缺陷 ⇒ 限流面形同虚设，恒不 429）
#
# 真服务 + 真管理端 API（非进程内调用）。
#
# 分桶手段：起服务时把 security.trusted_proxies 设为 127.0.0.0/8 ⇒ 直连对端落在
# 可信网段 ⇒ 采信 X-Forwarded-For（从右向左取第一个非可信跳）⇒ 管理端调用与探针
# 流量可用不同 XFF 分属两个桶。
#
# ⚠️ 管理端调用也走 global 桶（/admin/* 未归 login/upload/download）⇒ 把 global 调低
# 后管理端自己会被限流（这是修复后的**正确**行为）⇒ 每次管理端调用换一个客户端 IP。
# ⚠️ 客户端 IP 必须由**父 shell** 生成：setcfg 跑在 $(...) 命令替换的子 shell 里，
# 子 shell 内自增计数器与 $RANDOM 都带不回父 shell（每次都从同一起点派生 ⇒ 同一 IP）
# ⇒ 第三次调用必被自己的桶拦下（假红）。
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1
PORT=${PB_PROBE_PORT:-18937}
BASE="http://127.0.0.1:$PORT"
PROBE_XFF="10.0.0.2" # 探针流量的客户端 IP（被测桶）
ADMIN_SEQ=0          # 管理端调用序号（父 shell 侧自增 ⇒ 每次不同 IP）
DATA=$(mktemp -d /tmp/pb-rlhot.XXXXXX)
LOG="$DATA/server.log"
CFG="$DATA/config.yaml"
fail() {
  echo "FAIL: $*"
  cleanup
  exit 1
}
cleanup() {
  [ -n "${SRV_PID:-}" ] && kill "$SRV_PID" 2>/dev/null
  for p in $(lsof -nP -iTCP:"$PORT" -sTCP:LISTEN -t 2>/dev/null); do kill -9 "$p" 2>/dev/null; done
  sleep 1
  rm -rf "$DATA"
}
trap cleanup EXIT

# 派生一份临时配置：改端口 + 放开可信代理 + 数据目录
# PB_PROBE_REDIS_PORT 给了端口 ⇒ 起临时 Redis 并打开 rate_limit.use_redis
# （验 Redis 模式下的判定与降级；不设则走内存模式）。
REDIS_PORT="${PB_PROBE_REDIS_PORT:-}"
MODE="memory"
[ -n "$REDIS_PORT" ] && MODE="redis"
if [ -n "$REDIS_PORT" ]; then
  mkdir -p "$DATA/redis"
  redis-server --port "$REDIS_PORT" --bind 127.0.0.1 --daemonize yes \
    --dir "$DATA/redis" --save '' --appendonly no
  sleep 1
fi
mkdir -p "$DATA/data"
sed -e "s/^  port: 12345/  port: $PORT/" \
  -e "s/^  trusted_proxies: \[\]/  trusted_proxies: [\"127.0.0.0\/8\"]/" \
  -e "s#^  db_name: \"./data/fileCodeBox.db\"#  db_name: \"$DATA/data/fileCodeBox.db\"#" \
  server/configs/config.yaml >"$CFG"
if [ -n "$REDIS_PORT" ]; then
  sed -i '' -e "s/^  host: \"\"$/  host: \"127.0.0.1\"/" -e "s/^  port: 6379$/  port: $REDIS_PORT/" "$CFG"
  sed -i '' -e "s/^  use_redis: false$/  use_redis: true/" "$CFG"
  grep -q "use_redis: true" "$CFG" || fail "临时配置未打开 use_redis"
  echo "  ✓ Redis 模式（127.0.0.1:${REDIS_PORT}）"
fi
grep -q "port: ${PORT}" "$CFG" || fail "临时配置未改端口"
grep -q "127.0.0.0/8" "$CFG" || fail "临时配置未放开可信代理"

echo "▶ 起服务（端口 ${PORT}，临时配置）"
(cd server && PB_JWT_SECRET=$(openssl rand -hex 32) PB_ADMIN_PASSWORD=probe-admin-pass-2026 \
  go run ./cmd/server --config "$CFG" >"$LOG" 2>&1) &
SRV_PID=$!

code=000
for _ in $(seq 1 120); do
  code=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/live" 2>/dev/null || echo 000)
  [ "$code" = "200" ] && break
  sleep 1
done
[ "$code" = "200" ] || {
  tail -25 "$LOG"
  fail "服务未起来 (live=$code)"
}
echo "  ✓ /live 200"

TOK=$(curl -s -H "X-Forwarded-For: 10.0.0.1" -X POST "$BASE/admin/login" -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"probe-admin-pass-2026"}' | python3 -c 'import sys,json;d=json.load(sys.stdin);print((d.get("data") or {}).get("token") or "")' 2>/dev/null)
[ -n "$TOK" ] || {
  tail -25 "$LOG"
  fail "取不到 admin token"
}
AH="Authorization: Bearer $TOK"
echo "  ✓ admin token 取到"

# setcfg <json>：管理端改配置；客户端 IP 由父 shell 的 ADMIN_XFF_NOW 决定
setcfg() {
  curl -s -H "X-Forwarded-For: $ADMIN_XFF_NOW" -o /dev/null -w '%{http_code}' -X PUT "$BASE/admin/ratelimit/config" \
    -H "$AH" -H 'Content-Type: application/json' -d "$1"
}
next_admin_xff() {
  ADMIN_SEQ=$((ADMIN_SEQ + 1))
  ADMIN_XFF_NOW="10.1.$ADMIN_SEQ.1"
}

probe_global() { # 连打 N 次 ⇒ 输出「429 次数 第一条状态码」
  # ⚠️ 必须看**第一条**：桶耗尽后，
  #   - 未被重置 ⇒ 第一条仍 429；
  #   - 被重置（新桶 burst=1）⇒ 第一条 200（消费掉新桶那枚令牌），其后才 429。
  # 只看聚合计数区分不出来（重建后 3 次里也有 2 次 429）。
  local n=$1 blocked=0 c first=""
  for _ in $(seq 1 "$n"); do
    c=$(curl -s -H "X-Forwarded-For: $PROBE_XFF" -o /dev/null -w '%{http_code}' "$BASE/api/v1/notifies/public")
    [ -z "$first" ] && first=$c
    [ "$c" = "429" ] && blocked=$((blocked + 1))
  done
  echo "$blocked $first"
}

allowed_in_window() { # 连打 N 次 ⇒ 输出放行数（非 429 计 1）
  local n=$1 allowed=0 c
  for _ in $(seq 1 "$n"); do
    c=$(curl -s -H "X-Forwarded-For: $PROBE_XFF" -o /dev/null -w '%{http_code}' "$BASE/api/v1/notifies/public")
    [ "$c" != "429" ] && allowed=$((allowed + 1))
  done
  echo "$allowed"
}

TIGHT='{"config":{"global_qps":1,"upload_qps":100,"download_qps":100,"login_qps":100,"burst":1,"enabled":true,"block_on_limit":false,"block_seconds":0}}'
UNRELATED='{"config":{"global_qps":1,"upload_qps":100,"download_qps":100,"login_qps":120,"burst":1,"enabled":true,"block_on_limit":false,"block_seconds":0}}'
RELATED='{"config":{"global_qps":5,"upload_qps":100,"download_qps":100,"login_qps":120,"burst":5,"enabled":true,"block_on_limit":false,"block_seconds":0}}'

echo "▶ C) 设 global qps=1 burst=1 后打满桶（限流本身必须生效）"
next_admin_xff
rc=$(setcfg "$TIGHT")
[ "$rc" = "200" ] || fail "改限流配置失败 http=$rc"
read -r b1 first1 <<<"$(probe_global 6)"
echo "  6 次请求中 429 次数 = ${b1}（首条=${first1}）"
[ "$b1" -gt 0 ] || fail "global 桶未生效（0 次 429）⇒ 限流面形同虚设"
echo "  ✓ 限流在真服务上生效"

echo "▶ A) 改**无关**档位 login_qps 100→120：global 桶不得被重置"
next_admin_xff
rc=$(setcfg "$UNRELATED")
[ "$rc" = "200" ] || fail "改无关档位失败 http=$rc"
if [ "$MODE" = "memory" ]; then
  read -r b2 first2 <<<"$(probe_global 3)"
  echo "  内存模式：改无关档位后 3 次请求中 429 次数 = ${b2}（首条=${first2}）"
  [ "$first2" = "429" ] || fail "桶被重置——改无关档位后第一条请求被放行（首条=${first2}），旧实现会清空全体额度"
  echo "  ✓ 未被重置（首条仍 429）"
else
  sleep 1.2
  a2=$(allowed_in_window 6)
  echo "  Redis 模式：新窗口内放行数 = ${a2}（期望 1 = 原 qps 未被无关档位改动）"
  [ "$a2" -eq 1 ] || fail "每窗口放行数被改成 ${a2}（期望 1）⇒ 无关档位变更影响了生效额度"
  echo "  ✓ 未被重置（每窗口放行数仍为 1）"
fi

echo "▶ B) 改**相关**档位 burst 1→5：下一条请求即按新额度"
next_admin_xff
rc=$(setcfg "$RELATED")
[ "$rc" = "200" ] || fail "改相关档位失败 http=$rc"
if [ "$MODE" = "memory" ]; then
  read -r b3 first3 <<<"$(probe_global 8)"
  echo "  内存模式：改相关档位后 8 次请求中 429 次数 = ${b3}（首条=${first3}）"
  [ "$first3" != "429" ] || fail "新额度未生效（首条仍 429：速率被冻结在旧桶上）"
  echo "  ✓ 新额度已生效（首条即放行：burst 1→5 立刻按新桶判）"
else
  sleep 1.2
  a3=$(allowed_in_window 10)
  echo "  Redis 模式：新窗口内放行数 = ${a3}（期望 5 = 新 qps）"
  [ "$a3" -eq 5 ] || fail "新额度未生效（新窗口放行数=${a3}，期望 5）"
  echo "  ✓ 新额度已生效（新窗口按新 qps 计数）"
fi

echo "RESULT: PASS"
