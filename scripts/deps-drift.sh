#!/usr/bin/env bash
# 依赖漂移巡检：把「Go 地板漂移没人发现」变成一个**会自动开/关的 issue**。
#
# 为什么需要（2026-11-29 盘点实录）：gomod **有意不进 dependabot**（版本归发布列车，
# 双头管理必漂移）⇒ 漂移是常态，但**没有任何定期发现机制**——只靠 govulncheck
# 被动触发 + 专项趟车。本轮实测 core 的 oekit/pkg 落后 **10 个 minor**（v0.52→v0.62）
# 才被一次性人工盘点发现；同轮 concurrency/gormx/kitx 等 5 个包也各落后 3~6 个 minor。
#
# 判据（为什么不「有更新就报」）：
#   · 只看**直接依赖**（go.mod 非 indirect require）——间接层由 MVS/列车管，报了是噪音；
#   · **0.x 系按 minor 差判**（本生态 oekit 全在 0.x：minor 承载 BREAKING，是真正的
#     「跨过一段功能/修复积累」刻度；major 恒 0 没有信息量）；**≥1.x 系按 major 差判**；
#   · 触发线：0.x 的 minor 差 ≥ THRESHOLD（默认 5）或 ≥1.x 的 major 差 ≥ 1。
#     默认 5 的取法：本轮 pkg 落后 10 个 minor 才被发现 ⇒ 半程（5）就该有人知道；
#   · 未触发的更新**照录进 issue 正文**（信息面），但不开单（避免告警疲劳）；
#   · 全部落差在线内 ⇒ **本脚本自己关单**——别手工关，关了下次漂移还会开；
#   · **巡检自身空转也算失败**（go list 失败 / 一个模块都没扫到 ⇒ 直接红），绝不静默。
#
# 用法：bash scripts/deps-drift.sh [--dry-run] [--threshold N]
#       bash scripts/deps-drift.sh --selfcheck   # 离线自证（纯判定函数夹具，不碰网络/issue）
set -uo pipefail

# ── shellkit（巡检侧统一管道；与 ci-health.sh 同口径）──────────────────────
# vendor/shellkit 是上游镜像（由 scripts/vendor-shellkit.sh 物化）⇒ 勿手改。
# ⚠️ fail-closed：缺库就退 5，不静默退回手写实现。
HUB_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SK_BOOTSTRAP="$HUB_ROOT/vendor/shellkit/lib/bootstrap.sh"
if [ ! -r "$SK_BOOTSTRAP" ]; then
  echo "✗ 缺 $SK_BOOTSTRAP —— shellkit 没随仓入库" >&2
  echo "  修法: 在 hub 工作区跑 'bash scripts/vendor-shellkit.sh sync --all'" >&2
  exit 5
fi
# shellcheck source=vendor/shellkit/lib/bootstrap.sh
. "$SK_BOOTSTRAP"
export SHELLKIT_LANG="${SHELLKIT_LANG:-zh_CN}"

ISSUE_REPO="pigeonbox/pigeonbox"
ISSUE_TITLE="[依赖漂移] Go 直接依赖落后待抬"
THRESHOLD_MINOR=5
DRY_RUN=0
SELFCHECK=0
# 自测用：用本地夹具替代 go list 输出（只允许配 --dry-run，绝不会碰真实 issue）。
FIXTURE=""

cli_opt_init
cli_opt ISSUE_REPO --repo "" 1
cli_opt THRESHOLD_MINOR --threshold "" 1
cli_opt DRY_RUN --dry-run
cli_opt SELFCHECK --selfcheck
cli_opt FIXTURE --fixture "" 1
if ! cli_opts "$@"; then
  echo "用法: $0 [--dry-run] [--selfcheck] [--threshold N] [--repo owner/name] [--fixture drift.txt]" >&2
  exit 2
fi
[ -n "$FIXTURE" ] && DRY_RUN=1

# ── 判定函数（selfcheck 的靶子：只依赖纯文本输入，无网络/无 gh）────────────
# 输入行格式：path|当前版本|可更新版本（go list -m -u 的 .Update 过滤产物）
# 输出：触发行（同样格式），按判据过滤。
judge_drift() {
  local threshold="$1"
  awk -F'|' -v th="$threshold" '
    NF < 3 { next }
    {
      cur = $2; upd = $3
      # 取数字部分（**先剥 v 前缀**——否则 "v1"+0=0 会把 1.x 误判成 0.x；再去预发布后缀）
      sub(/^v/, "", cur); sub(/^v/, "", upd)
      split(cur, c, /[.+-]/); split(upd, u, /[.+-]/)
      cmaj = c[1] + 0; cmin = c[2] + 0
      umaj = u[1] + 0; umin = u[2] + 0
      if (umaj > cmaj) { print; next }              # ≥1.x major 落后（含 0→1）
      if (cmaj == 0 && umaj == 0 && (umin - cmin) >= th) { print; next }  # 0.x minor 差
      # 其余（patch 差 / minor 差在线内 / 降级怪相）不触发
    }'
}

# ── selfcheck：夹具过 judge_drift，断言触发集合逐行相等 ────────────────────
selfcheck() {
  local tmp out want rc=0
  tmp="$(mktemp -d)"
  cat >"$tmp/in.txt" <<'EOF'
github.com/oekit/pkg|v0.52.0|v0.62.0
github.com/oekit/concurrency|v0.38.1|v0.41.0
github.com/oekit/core|v0.15.4|v0.16.0
golang.org/x/crypto|v0.58.0|v0.59.0
github.com/stretchr/testify|v1.12.1|v2.0.0
github.com/foo/bar|v1.2.3|v1.2.4
github.com/oekit/gormx|v0.12.2|v0.17.0
EOF
  # 期望说明（阈值 5）：
  #   pkg 0.52→0.62 minor 差10 ≥5 ⇒ 触发；concurrency 0.38→0.41 差3 <5 ⇒ 不触发；
  #   core 0.15→0.16 差1 ⇒ 不触发；x/crypto 0.58→0.59 差1 ⇒ 不触发；
  #   testify 1→2 major ⇒ 触发；foo/bar 1.2.3→1.2.4 patch ⇒ 不触发；
  #   gormx 0.12→0.17 差5 ≥5 ⇒ 触发。
  cat >"$tmp/want.txt" <<'EOF'
github.com/oekit/pkg|v0.52.0|v0.62.0
github.com/stretchr/testify|v1.12.1|v2.0.0
github.com/oekit/gormx|v0.12.2|v0.17.0
EOF
  want="$(cat "$tmp/want.txt")"
  out="$(judge_drift "$THRESHOLD_MINOR" <"$tmp/in.txt")"
  if [ "$out" != "$want" ]; then
    echo "✗ selfcheck 失败：判定输出与期望不符" >&2
    echo "--- got ---"
    echo "$out" >&2
    echo "--- want ---"
    echo "$want" >&2
    rc=1
  else
    echo "✓ selfcheck：judge_drift 判定与夹具一致（触发/排除逐行对齐）"
  fi
  rm -rf "$tmp"
  return $rc
}

if [ "$SELFCHECK" -eq 1 ]; then
  selfcheck
  exit $?
fi

# ── 工作区模块清单：go.work 的 use(...) ─────────────────────────────────────
workspace_modules() {
  # POSIX awk 无 \s：用 [ \t] 剥空白（BSD awk 下 \s 不生效 ⇒ 残留 tab ⇒ 路径错判空转）
  awk '/^use \(/{f=1;next} f&&/^\)/{f=0} f{gsub(/^[ \t]+|[ \t]+$/,""); if($0!="") print $0}' "$HUB_ROOT/go.work" 2>/dev/null
}

# ── 主流程 ────────────────────────────────────────────────────────────────
log_info "依赖漂移巡检（0.x minor≥${THRESHOLD_MINOR} / ≥1.x major≥1；直接依赖）"

# 1) 直接依赖集合（各 use 模块 go.mod 的非 indirect require）
direct_set="$(mktemp)"
mods_scanned=0
while IFS= read -r d; do
  [ -z "$d" ] && continue
  if [ ! -f "$HUB_ROOT/$d/go.mod" ]; then
    echo "✗ 模块 $d/go.mod 缺失 —— 巡检射程不完整（空转判红）" >&2
    rm -f "$direct_set"
    exit 3
  fi
  (cd "$HUB_ROOT/$d" && go mod edit -json 2>/dev/null |
    jq -r '.Require[]? | select(.Indirect|not) | .Path' 2>/dev/null) >>"$direct_set"
  mods_scanned=$((mods_scanned + 1))
done <<EOF
$(workspace_modules)
EOF
if [ "$mods_scanned" -eq 0 ]; then
  echo "✗ 一个模块都没扫到 —— go.work 缺失或为空（空转判红）" >&2
  rm -f "$direct_set"
  exit 3
fi
sort -u "$direct_set" -o "$direct_set"
log_info "扫描模块 $mods_scanned 个，直接依赖 $(wc -l <"$direct_set" | tr -d ' ') 个"

# 2) 可更新面（workspace 单发；夹具模式离线替代）
updates="$(mktemp)"
if [ -n "$FIXTURE" ]; then
  cp "$FIXTURE" "$updates"
else
  if ! go list -m -u -f '{{if .Update}}{{.Path}}|{{.Version}}|{{.Update.Version}}{{end}}' all \
    2>/dev/null | grep -v '^$' >"$updates"; then
    echo "✗ go list -m -u 失败（空转判红）" >&2
    rm -f "$direct_set" "$updates"
    exit 3
  fi
fi

# 3) 只留直接依赖的更新 → 判定
direct_updates="$(mktemp)"
while IFS='|' read -r p c u; do
  [ -z "$p" ] && continue
  if grep -qxF "$p" "$direct_set" 2>/dev/null; then
    echo "$p|$c|$u" >>"$direct_updates"
  fi
done <"$updates"
findings="$(judge_drift "$THRESHOLD_MINOR" <"$direct_updates" | sort)"

# 豁免清单（口径同 .gitleaks.toml allowlists：写明理由；只影响触发，不隐藏信息面）
allow_file="$HUB_ROOT/scripts/deps-drift-allowlist.txt"
allowed_paths=""
if [ -f "$allow_file" ]; then
  allowed_paths="$(grep -v '^#' "$allow_file" | grep -v '^$' | cut -d'|' -f1)"
fi
exempted=""
if [ -n "$allowed_paths" ] && [ -n "$findings" ]; then
  # ⚠️ 过滤结果必须落 mktemp 文件：曾误写 "$findings.filtered"（把多行内容当文件名）
  # ⇒ cat 失败 ⇒ findings 被清空 ⇒ 真实环境恒绿不报（端到端夹具演练抓到）。
  filtered="$(mktemp)"
  while IFS= read -r line; do
    p_path="${line%%|*}"
    if printf '%s\n' "$allowed_paths" | grep -qxF "$p_path"; then
      exempted+="$line"$'\n'
    else
      printf '%s\n' "$line"
    fi
  done <<<"$findings" >"$filtered"
  exempted="$(printf '%s' "$exempted")"
  findings="$(cat "$filtered")"
  rm -f "$filtered"
fi

# 4) 组装 issue 正文（触发项在前，其余照录；delta 由内联 python 算）
body="$(mktemp)"
{
  echo "## 触发项（0.x minor 差 ≥ ${THRESHOLD_MINOR} 或 ≥1.x major 落后）"
  echo
  if [ -n "$findings" ]; then
    echo "| 直接依赖 | 当前 | 最新 | 差 |"
    echo "|---|---|---|---|"
    while IFS='|' read -r p c u; do
      [ -z "$p" ] && continue
      d="$(
        python3 - "$c" "$u" <<'PY'
import sys,re
def nums(v): return [int(x) for x in re.findall(r'\d+', v)[:3]]
c,u=nums(sys.argv[1]),nums(sys.argv[2])
if u[0]!=c[0]: print(f"major {c[0]}→{u[0]}")
elif u[1]!=c[1]: print(f"minor {c[1]}→{u[1]}（差{u[1]-c[1]}）")
else: print(f"patch {c[2]}→{u[2]}")
PY
      )"
      echo "| \`$p\` | $c | $u | $d |"
    done <<<"$findings"
  else
    echo "_（无）_"
  fi
  echo
  if [ -n "${exempted:-}" ]; then
    echo "## 已豁免（不触发开单，理由见豁免清单）"
    echo
    echo '```'
    printf '%s' "$exempted"
    echo '```'
    echo
  fi
  echo "## 全部直接依赖更新（信息面，未触发）"
  echo
  echo '```'
  if [ -s "$direct_updates" ]; then
    comm -23 <(sort "$direct_updates") <(printf '%s\n' "$findings" | grep -v '^$' | sort) 2>/dev/null
  fi
  echo '```'
  echo
  echo "> 巡检：\`scripts/deps-drift.sh\`（周巡）。抬法按 release-rules：库线钉版单独抬且发新号；"
  echo "> 产品线钉版归列车（make train-bump）。本单由巡检自动开/关，**全绿后自动关闭，勿手工关**。"
} >"$body"

# 5) 空转复核：触发与否都必须有扫描产物
if [ ! -s "$direct_updates" ] && [ -z "$findings" ]; then
  # 直接依赖全部无更新也是合法结果（不算空转——mods_scanned>0 已保证）
  log_info "直接依赖零更新（全新状态）"
fi

# 6) issue 生命周期（ci-health 同款）
existing="$(gh issue list --repo "${ISSUE_REPO}" --state open --limit 100 --json number,title \
  --jq ".[] | select(.title == \"${ISSUE_TITLE}\") | .number" 2>/dev/null | head -1)"

if [ -n "$findings" ]; then
  if [ -n "$existing" ]; then
    log_info "更新已有 issue #${existing}（触发 $(printf '%s\n' "$findings" | grep -c . || echo 0) 项）"
  else
    log_info "新开 issue：${ISSUE_TITLE}"
  fi
  if [ "$DRY_RUN" -eq 1 ]; then
    log_info "[dry-run] 正文预览："
    cat "$body"
  else
    if [ -n "$existing" ]; then
      gh issue edit "${existing}" --repo "${ISSUE_REPO}" --body-file "$body" >/dev/null
    else
      gh issue create --repo "${ISSUE_REPO}" --title "${ISSUE_TITLE}" --body-file "$body" >/dev/null
    fi
  fi
else
  if [ -n "$existing" ]; then
    log_info "全部在线内 ⇒ 关闭 #${existing}"
    [ "$DRY_RUN" -eq 1 ] || gh issue close "${existing}" --repo "${ISSUE_REPO}" \
      --comment "依赖漂移巡检：直接依赖全部回到判据线内（0.x minor 差 < ${THRESHOLD_MINOR} 且无 major 落后），自动关单。" >/dev/null
  else
    log_info "全部在线内，无待办单"
  fi
fi

rm -f "$direct_set" "$updates" "$direct_updates" "$body"
log_info "✓ 巡检完成（模块 $mods_scanned 个）"
