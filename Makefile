.PHONY: setup update build test vet lint smoke smoke-full docker compose-up compose-down nas-check nas-sync nas-gate vendor-sync vendor-check shellkit-pin-check device-shell-check gofmt-check required-checks errcode-gate trainctl train train-verify train-preflight train-status agents-guard train-bump train-bump-local train-run-local train-tag train-advance train-finalize clean pins

# PigeonBox umbrella —— 一次 clone 拉齐全部模块并统一构建。
# 模块仓库(contracts/core/server/frontend/fnos/openwrt/p2p + NAS 打包四仓
# synology/qnap/ugreen/terramaster)由 scripts/setup.sh 拉入本目录,
# go.work 联编本地改动(打包四仓纯 shell 不参与);各模块亦可独立构建(go.mod 均为正式版本依赖)。

SERVER_IMAGE ?= pigeonbox-server:dev

# go.work 引用的模块目录缺失时,go 命令只会报晦涩的 "go.work 解析错误"——
# 先探目录,缺了给明确指引(build/test/vet 共用)。
WORKSPACE_GUARD = for d in $$(awk '/^use \($$/,/^\)$$/' go.work | grep -oE '\./[A-Za-z0-9_-]+'); do \
	  if [ ! -d "$$d" ]; then \
	    echo "✗ 模块目录 $$d 不存在——go.work 需要它:若曾用 SETUP_<名>=0 跳过拉取,先跑 make setup;或手动移除 go.work 里对应的 use 行" >&2; exit 1; fi; done

## 全流程:拉模块 → 全仓测试 → 构建 server 二进制
all: setup test build

setup:            ## 拉齐/更新十三个模块仓库(幂等;SETUP_<名>=0 可跳过任一)
	./scripts/setup.sh

update: setup

build:            ## workspace 联编 Go 模块(产物 bin/)
	@$(WORKSPACE_GUARD)
	go build -o bin/ ./contracts/... ./core/... ./server/... ./p2p/...
	@echo "✓ build OK → bin/"

test:             ## 全仓 Go 测试 + 前端双仓(typecheck+core 单测)
	@$(WORKSPACE_GUARD)
	go test ./contracts/... ./core/... ./server/... ./fnos/... ./openwrt/... ./qnap/... ./p2p/...
	# 发布编排器(独立模块,不在 go.work 内)——此前既不在 make test 也不在任何
	# CI 里,约 2.8k 行决定 16 仓版本号的代码只有人肉 review
	(cd release/trainctl && GOWORK=off go test ./...)
	# 官方 Go SDK(hub#367,独立模块同 trainctl 惯例;消费 go.mod 钉版 contracts)
	(cd sdk/go && GOWORK=off go test ./...)
	cd frontend-core && ([ -d node_modules ] || npm ci) && npm run typecheck && npm test
	cd frontend && ([ -d node_modules ] || npm ci) && npm run typecheck

vet:
	@$(WORKSPACE_GUARD)
	go vet ./contracts/... ./core/... ./server/... ./fnos/... ./openwrt/... ./qnap/... ./p2p/...
	(cd release/trainctl && GOWORK=off go vet ./...)
	(cd sdk/go && GOWORK=off go vet ./...)

lint:             ## golangci-lint 各 Go 模块（CI 同款门禁；本地提交前建议跑，防 lint 溜进 CI）
	@bash scripts/check-action-pins.sh
	@bash scripts/check-nas-sync-gate.sh
	@bash scripts/check-gofmt-all.sh
	@bash scripts/check-shfmt.sh
	@bash scripts/check-required-checks.sh
	@bash scripts/check-setup-modules-match.sh
	@bash scripts/check-csp-connect-src.sh
	@bash scripts/check-errcode-cross-repo.sh
	@bash scripts/check-device-shell-ash.sh
	@bash scripts/check-shellkit-vendor.sh
	@bash scripts/check-shellkit-pin.sh
	@command -v golangci-lint >/dev/null || { echo "golangci-lint 未安装: brew install golangci-lint"; exit 1; }
	for m in contracts core server fnos openwrt qnap p2p; do echo "── $$m"; (cd $$m && golangci-lint run ./...); done
	# sdk/go 不在 go.work 内 ⇒ 必须 GOWORK=off（否则去读 hub 根 go.work 缺目录报错）
	echo "── sdk/go"; (cd sdk/go && GOWORK=off golangci-lint run ./...)
	@echo "✓ lint OK"

pins:             ## action pin 完整性（格式+一致性；加 --remote 再验远端 commit）
	@bash scripts/check-action-pins.sh $(PINS_ARGS)

gofmt-check:      ## 各 Go 模块 gofmt 漂移检查（本地提交前拦：漂移会让 CI 的 gofmt 步先红、后面的门禁全被 skip）
	@bash scripts/check-gofmt-all.sh

shfmt-check:      ## 全仓在库 shell 脚本 shfmt 漂移检查（口径 shfmt -i 2 -ci，版本钉 v3.14.1）
	@bash scripts/check-shfmt.sh

required-checks:  ## hub 的 CI 是否挂在 main 的合并路径上（分支保护 required checks）
	@bash scripts/check-required-checks.sh

setup-modules:    ## go.work 的模块是否都能被 scripts/setup.sh 拉到（工作区可构建性）
	@bash scripts/check-setup-modules-match.sh

csp-check:        ## CSP connect-src 可注入且无通配（frontend#169；浏览器预签名直传防线）
	@bash scripts/check-csp-connect-src.sh --selfcheck
	@bash scripts/check-csp-connect-src.sh

errcode-gate:     ## 错误码跨仓对账（契约 ⇄ 前端映射 ⇄ 五门语言 ⇄ 已发布基线；L2 层）
	@bash scripts/check-errcode-cross-repo.sh --selfcheck
	@bash scripts/check-errcode-cross-repo.sh

smoke: build      ## 本地起 server 并跑冒烟(健康检查 /live + /readyz;全量断言见 scripts/smoke-full.sh)
	@set -euo pipefail; \
	cd server && mkdir -p data logs && \
	PB_JWT_SECRET=$$(openssl rand -hex 32) PB_DISABLE_DEFAULT_ADMIN=true \
	  go run ./cmd/server --config ./configs/config.yaml & \
	PID=$$!; trap 'kill $$PID 2>/dev/null || true' EXIT; \
	for i in $$(seq 1 30); do \
	  curl -sf http://localhost:12345/live >/dev/null 2>&1 && break; \
	  sleep 1; \
	done; \
	curl -sf http://localhost:12345/live && echo "" && \
	curl -sf http://localhost:12345/readyz && echo "" && \
	echo "✓ smoke OK"

smoke-full:       ## 全能力真机冒烟(49 项断言;独立端口/临时数据目录/临时 Redis,跑完即清理)
	bash scripts/smoke-full.sh

docker:           ## 本地构建双镜像: server(纯后端) + frontend(nginx 静态+反代)
	docker build -f server/Dockerfile -t $(SERVER_IMAGE) .
	docker build -f frontend/Dockerfile -t ghcr.io/pigeonbox/frontend:latest frontend/

compose-up:       ## docker compose 起前后端分离栈(默认拉 ghcr 镜像;BUILD=1 本地构建;NGINX=1 加反代)
	docker compose up -d $${BUILD:+--build} $${NGINX:+--profile nginx}

compose-down:
	docker compose --profile nginx down

nas-check:         ## NAS 打包三仓共享资产漂移校验(对 deploy/nas/ 模板;qnap 已切原生不消费)
	bash deploy/nas/sync.sh check --all

vendor-sync:       ## 把 hub 的 vendor/shellkit(真相源)物化到各平台仓(逐仓分别提 PR)
	bash scripts/vendor-shellkit.sh sync --all

vendor-check:      ## 全生态 vendor 副本漂移门禁(真相源=hub;退出码5=有漂移)
	bash scripts/check-shellkit-vendor.sh

shellkit-pin-check: ## 真相源钉版对账(防 'shellkit upgrade' 把未发版上游静默降级;退出码5=与钉版不符)
	bash scripts/check-shellkit-pin.sh

device-shell-check: ## 设备侧脚本 POSIX/ash 边界门禁(busybox ash 装不了 bash 库)
	bash scripts/check-device-shell-ash.sh

nas-sync:          ## hub 模板物化到 NAS 打包三仓(改模板后跑;CI 有漂移门禁兜底)
	bash deploy/nas/sync.sh sync --all

# ── 发布列车 v2(trainctl 状态机编排器;设计稿 docs/specs/2026-10-12-release-train-v2-design.md)──
# 常规发版全部在 hub CI 跑(train-orchestrator 工作流);本地目标=薄壳 dispatch + 应急逃生门。
#
# ⭐ 2026-10-27 起:**一条命令开完整趟车** = `make train TRAIN=<列车号>`。
# 列车在**同一次 CI 运行内**自轮询到底:库线(发 tag+等可消费) → bump → 等 PR 合并
# → tag → 等产物齐 → charts → 全量 verify → 出 hub 快照。发车者不用再记
# 「bump 完还要跑 advance」,也不用人工算库线钉版(默认自动跟随各库仓最新已发布 tag)。

trainctl:          ## 构建编排器 → bin/trainctl
	cd release/trainctl && GOWORK=off go build -o ../../bin/trainctl .
	@echo "⚠ bin/trainctl 是**未入库的本地产物**（/bin/ 在 .gitignore 里）⇒ 直接跑 ./bin/trainctl 可能用到陈旧二进制：2026-10-27 实录（12:46 的旧产物缺了「bump 同步改写文档站 CLI 页」功能与随后的正则修复 ⇒ bump 漏改 docs-site/guide/cli.md ⇒ 文档对账门禁红、这趟车卡住）。列车操作一律走 make 目标（都依赖 trainctl 目标 ⇒ 先重建）或 make train（走 CI，产物必然是新的）。"

train:            ## **开一趟车**(CI 一条命令到底): make train TRAIN=4.0.6 [SET="core=v0.32.21"] [HOTFIX=true] [FREEZE=true] [TIMEOUT=90m]
	@test -n "$(TRAIN)" || { echo "用法: make train TRAIN=<列车号,如 4.0.6>"; exit 2; }
	gh workflow run train-orchestrator.yml -R pigeonbox/pigeonbox -f phase=run -f train=$(TRAIN) $(if $(SET),-f set="$(SET)") $(if $(HOTFIX),-f hotfix=$(HOTFIX)) $(if $(FREEZE),-f freeze_libs=true) $(if $(TIMEOUT),-f timeout=$(TIMEOUT))
	@sleep 3; \
	status=$$(gh run list -R pigeonbox/pigeonbox --workflow train-orchestrator.yml --event workflow_dispatch --limit 1 --json status,conclusion,databaseId --jq '.[0] | "\(.databaseId) \(.status) \(.conclusion)"' 2>/dev/null || true); \
	echo "已 dispatch: $$status"; \
	case "$$status" in *cancelled*) echo "✗ 本次 Train Orchestrator 运行已被取消（hub#525），请核查并发队列" >&2; exit 1 ;; esac; \
	echo "跟进度: gh run list -R pigeonbox/pigeonbox --workflow train-orchestrator.yml --limit 3"

train-verify: trainctl ## 发布列车对账(CI 同款 train-verify 工作流;漂移即失败)
	./bin/trainctl verify

train-preflight: trainctl ## 发车前六道闸只读预演(不写任何东西;红=发不了车)
	@test -n "$(TRAIN)" || { echo "用法: make train-preflight TRAIN=<列车号>"; exit 2; }
	./bin/trainctl preflight TRAIN=$(TRAIN)

train-status: trainctl ## 列车进度一屏(相位/卡点/PR checks/产物缺口/哨兵)
	./bin/trainctl status

agents-guard:       ## AGENTS.md 薄索引守卫(≤24KB/指针/重复/锚点;读 ../AGENTS.md)
	@bash scripts/check-agents-md.sh

train-bump:        ## [旧接口]只开列车(不推进): make train-bump TRAIN=4.0.6 [SET="core=v0.32.21"] [HOTFIX=true]
	@test -n "$(TRAIN)" || { echo "用法: make train-bump TRAIN=<列车号>"; exit 2; }
	gh workflow run train-orchestrator.yml -R pigeonbox/pigeonbox -f phase=bump -f train=$(TRAIN) $(if $(SET),-f set="$(SET)") $(if $(HOTFIX),-f hotfix=$(HOTFIX))
	@echo "已 dispatch;跟进度: gh run list -R pigeonbox/pigeonbox --workflow train-orchestrator.yml --limit 3"

train-advance: trainctl ## [旧接口]单步推进状态机(回调/sweep 之外的应急唤醒)
	./bin/trainctl advance

train-finalize: train-advance ## [旧接口]别名:终验并出 hub v<train> Latest 快照(advance 能进则进)

train-run-local: trainctl ## 应急逃生门:本地直跑整趟车 —— run **恒实际执行**(建 PR/合并/推 tag),无缺省 dry-run。不带 ARGS 拒绝执行;真预览用 train-bump-local 或 ARGS="--dry-run";正式开车用 make train TRAIN=<列车号>
	@test -n "$(ARGS)" || { \
	  echo "✗ train-run-local 缺 ARGS —— run 恒实际执行(建 PR/合并/推 tag),**没有**缺省 dry-run(2026-11-13 事故:按旧文案当预览跑,整趟车真开出去了)"; \
	  echo "  用法: make train-run-local TRAIN=<列车号> ARGS=--push      # 实际执行"; \
	  echo "        make train-run-local TRAIN=<列车号> ARGS=--dry-run   # 只读预览(不发 tag/不推 PR/不等待)"; \
	  echo "        make train-bump-local TRAIN=<列车号>                 # 只预览 bump 计划"; \
	  echo "        make train TRAIN=<列车号>                            # 正式开车(CI 一条命令到底)"; \
	  exit 2; }
	@case " $(ARGS) " in *" --push "*|*" --dry-run "*) ;; *) \
	  echo "✗ ARGS=$(ARGS) 未声明执行模式 —— run 恒实际执行,须显式 ARGS=--push(真执行)或 ARGS=--dry-run(只读预览)"; exit 2 ;; esac
	./bin/trainctl run TRAIN=$(TRAIN) $(ARGS)

train-bump-local: trainctl ## 应急逃生门:本地直跑 bump(缺省 dry-run 零落盘;ARGS="--push" 实际执行)
	./bin/trainctl bump TRAIN=$(TRAIN) $(ARGS)

train-tag: trainctl  ## 手动推 tag 阶段(通常由 advance 自动衔接,仅应急单独跑)
	./bin/trainctl tag

nas-gate:         ## NAS 漂移门禁的检出形态判别（分支/游离 HEAD 结论必须一致）
	@bash scripts/check-nas-sync-gate.sh

clean:
	rm -rf bin/
