# 分层质量矩阵 L1–L8：全景与三项强制测试落地状态

> 来源：[pigeonbox/pigeonbox#364](https://github.com/pigeonbox/pigeonbox/issues/364)
> （2026-11-14 生态技术评审 §六「从有 CI 到有可信质量证据」）。
> 本文是矩阵的**全景索引**：每层的覆盖判据、现状证据、缺口与归属仓。
> **2026-11-18 更新**：原 §3 列的「本轮不做、按层排期」六项剩余矩阵项，已随
> 6.2.0 → 6.6.0 五趟车**全部兑现**（逐条交付出处见 §3）；本轮挖出并修复的真实缺陷见 §4；
> 仍未关闭的外部条件与已知缺口见 §5（**如实登记，未粉饰**）。

## 1. 矩阵定义

| 层 | 覆盖 | 判据（什么算这层的证据） | 现状 | 缺口 |
|---|---|---|---|---|
| L1 单元 | 状态机、配额规则、计次语义、认证失败分支 | 仓内 `go test` 表驱动用例 | 已有（既有）：core 全量单测 + 路由守卫（`bootstrap` 测试） | — |
| L2 契约 | IDL 生成漂移、错误码语义、跨版本前后端兼容 | contracts 三条生成链 `CHECK=1` + openapi/gen-ts `--check` | **已建**：contracts 错误码基线（67 码）+ `--check` 自检 + core 侧业务码登记守卫 + hub 侧跨仓对账门禁 + **跨版本断言**（老前端 × 新契约，6.7.0） | — |
| L3 集成 | SQLite/MySQL/PG、Redis、S3 兼容（MinIO 协议面）、WebDAV | 换库真 PG/MySQL（core ci.yml:130） | **已建**：真 PG/MySQL（既有）+ S3 兼容（RustFS 真后端）/ WebDAV 常态化集成用例（新增） | 已知缺口：WebDAV 分片合并全量进内存等（§5；远端孤儿清理扫不到/Key 口径已随 core#243 修复） |
| L4 端到端 | 发布制品真装 → 登录/上传/取件/删除/恢复 | 真机冒烟 `scripts/smoke-full.sh`（49+ 项） | 已有（既有）：真机冒烟（hub CI smoke job） | — |
| L5 并发 | 同 upload_id Complete、配额竞争、下载计次、重复请求 | -race 下 N 并发断言唯一性 | **已建**：100 并发 Complete 幂等（既有）+ 取件计次并发 + 自定义取件码风暴 + 配额账本目录维度并发 + **匿名日配额字节维度 / 已扣次取件仍可交付 / singleflight 回源收敛**（6.7.0 新增） | 已知缺口：目录配额的跨副本并发不在覆盖内（§5） |
| L6 故障注入 | 存储失联、Redis 故障、Pod Kill、断网、磁盘满 | 故障注入后断言降级/恢复行为 | **已建**：16 个测试文件 / 37 个用例 / 5 个真实缺陷已修 + **声明式矩阵 + 双向对账门禁 + 统一注入面**（6.7.0 新增，18 条用例 / 5 类故障） | — |
| L7 升级 | N-1/N-2 升级、数据完整性、配置迁移、失败回滚 | 破坏性升级失败后可恢复/可回滚的自动化断言 | **已建**：三端升级断言收编（既有）+ N-1/N-2 制品级矩阵 + 迁移失败注入 + **演练触发修复 + 层级维度 + 首格 device 级真机实证**（6.7.0 新增） | 已知缺口：desktop 不做脚本化升级演练（§5） |
| L8 安全 | 认证旁路、越权、SSRF、取件码枚举、路径逃逸、资源耗尽 | 专项安全用例 + security.yml | **已建**：系统化矩阵 + 双向对账门禁（新增）+ 下载令牌密钥数据竞争修复 | 已知缺口：SSRF 拨号期 TOCTOU（§5） |

## 2. 三项强制测试（issue 正文明示的最小可交付）

| # | 测试 | 层 | 落点 | 判据 | 负对照（改坏必红） | 状态 |
|---|---|---|---|---|---|---|
| ① | 100 并发 Complete 幂等 | L5 | core：`app/presign/force3_concurrent100_test.go`、`gen/handler/chunk/force3_concurrent100_test.go` | 100 方全部成功、同分享码；分享表恰 1 行；`uploads/` 合并产物恰 1 份 | 撤 `uploadlock.Lock` ⇒ 两用例均红（实跑：presign 建分享数≠1；chunk 无锁合并互相踩踏 500） | ✅ 已落 core CI（`go test -race ./...`） |
| ② | 可恢复备份：隔离目录逐文件 sha256 | L4/L7 | core：`app/backup/force3_restore_isolated_test.go` | 源/目标各自独立 DataPath+DB；每对象落盘 sha256 == manifest 摘要 == 源原始内容；文件数恰等 manifest 对象数 | restore 落盘前翻转首字节 ⇒ 三对象 sha256 断言全红（实跑） | ✅ 已落 core CI |
| ③ | 破坏性升级可恢复（统一入口） | L7 | hub：`scripts/check-upgrade-recoverability.sh` + ci.yml `upgrade-recoverability` job | 三端（qnap/synology/fnos）升级套件全绿 **且** 关键升级断言必须出现在输出（断言消失=红）：截断包中止 / 备份失败中止 / 快照轮转+逐字一致 / 换装断言+C7 负对照 | `--selfcheck` 五形态：跳过放行、半截检出红、全绿放行、套件红⇒红、断言缺失⇒红（实跑全过） | ✅ 已挂 hub CI |

### ③ 的覆盖语义（按平台语义映射 issue 三种失败）

| issue 要求 | 平台断言（既有测试收编，本脚本不重写） |
|---|---|
| 升级中断 | qnap：截断包在解包前被拦下 ⇒ 已装内容原封不动 |
| 空间不足 | qnap/synology：备份 cp 失败 ⇒ 中止安装/升级（真 ENOSPC 无法离线注入，以 cp 失败走同一中止分支代理），中止路径不留下半份快照 |
| 迁移失败可回滚 | qnap/synology：preupgrade 快照业务库、轮转保留 3 份、快照与源库逐字一致（回滚点物证）；fnos：换装失败网关/版本断言非 0 退出 + 补救命令 |

## 3. 剩余矩阵项 —— 已全部兑现（逐条列交付出处）

> 2026-11-16 立项时列的「本轮不做、按层排期」六项，已随 6.2.0 → 6.6.0 五趟车**全部兑现**。

> 本节与 ROADMAP 里的数字均为**实测值**（取自各仓**合并后**的提交，非计划值）：
> core#228 = 16 个测试文件 / 2637 行新增 / 37 个新用例；
> core#229 = `pkg/l8/matrix.json` 828 行 + 10 个新测试文件。

| 原剩余项 | 交付出处 |
|---|---|
| **L5**：配额竞争（reserve/扣减并发）、下载计次并发、重复请求风暴 | 取件计次并发 + 自定义取件码并发风暴（6.2.0）· 配额账本目录维度并发（6.5.0）—— [core#227](https://github.com/pigeonbox/core/pull/227) · [core#230](https://github.com/pigeonbox/core/pull/230) |
| **L6 整层**：存储失联 / Redis 故障 / Pod Kill / 断网 / 磁盘满的故障注入框架与代表用例 | L6 故障注入整层（16 个测试文件 / 2637 行 / 37 个用例）+ 5 个真实缺陷修复 —— [core#228](https://github.com/pigeonbox/core/pull/228) |
| **L7**：N-1/N-2 制品级升级矩阵（真装 → 升级 → 数据完整性对账）、迁移中途失败注入 | 静态门禁 + 发布后真演练（6 平台 12/12 格全绿）+ 迁移失败注入（统一入口由五形态扩到七形态）—— [hub#423](https://github.com/pigeonbox/pigeonbox/pull/423) |
| **L8 整层**：认证旁路 / 越权 / SSRF / 取件码枚举 / 路径逃逸 / 资源耗尽的系统化安全用例矩阵 | 系统化矩阵（机器可读清单）+ AST 级双向对账门禁 + 下载令牌密钥数据竞争修复 —— [core#229](https://github.com/pigeonbox/core/pull/229) |
| **L2**：跨版本前后端错误码兼容的常态化断言 | contracts 错误码基线（67 码）+ `--check` 自检 + core 侧业务码登记守卫 + hub 侧跨仓对账门禁 —— [contracts#37](https://github.com/pigeonbox/contracts/pull/37) · [contracts#38](https://github.com/pigeonbox/contracts/pull/38) · [frontend-core#123](https://github.com/pigeonbox/frontend-core/pull/123) · [frontend-core#124](https://github.com/pigeonbox/frontend-core/pull/124) · [hub#420](https://github.com/pigeonbox/pigeonbox/pull/420) · [core#227](https://github.com/pigeonbox/core/pull/227) |
| **L3**：S3 兼容 / WebDAV 常态化集成用例 | 进程内真 WebDAV 服务 + **RustFS 真后端**（MinIO 兼容服务端，GitHub Release 资产 sha256 钉版；2026-11-18 实测 MinIO 官方 Docker Hub / quay.io / dl.min.io 三路均不可匿名获取，钉 MinIO 容器只会恒红）+ env 门控 + 「没扫到 ⇒ 判红」开关 + 8 项负对照自检 —— [core#231](https://github.com/pigeonbox/core/pull/231) |

## 4. 本轮挖出并修复的真实缺陷

> 补质量证据的过程本身就是找缺陷的过程：下表每一条都是**先由机械判据暴露、再当场修掉**的，
> 不是审计清单里的「已知问题」。

| 缺陷 | 位置 | 后果 | 修法 | 交付 PR |
|---|---|---|---|---|
| 基线生成脚本的 EXIT trap 覆盖退出码（成功哨兵形态） | contracts `scripts/gen-errcode-baseline.sh` | 脚本报错却 `exit 0` ⇒ 本地 `&&` 链假绿、CI 才红 | trap 内先取 `$?`：`rc≠0` 原样退出，`rc=0` 且成功哨兵未置位 ⇒ 退出 1 | [contracts#38](https://github.com/pigeonbox/contracts/pull/38) |
| 手抄错误码表漏 30014（手抄 66 条 vs 真相源 67 条） | frontend-core 错误码映射表 | 该码在五门语言里没有文案 ⇒ 界面显示键名原文 | 消灭手抄表，改为机器推导的**四向守卫**（键形 / 语义 / 映射⇄五门语言双向 / 未知码段位兜底） | [frontend-core#123](https://github.com/pigeonbox/frontend-core/pull/123) |
| 10 个已登记业务码的 HTTP 映射全落 HTTP 200 | core `pkg/resp` 错误码→HTTP 映射 | 业务错误进 200，客户端分辨不出成败 | 补齐映射（`10000`→500、`20010`→404、`40004`/`40009`→403、`40007`→401、`40010`/`40011`→400、`90001`~`90003`→502） | [core#227](https://github.com/pigeonbox/core/pull/227) |
| 单文件直传建分享失败未回滚已落盘文件 | core 直传建分享路径 | 孤儿文件不计入配额账本 ⇒ **磁盘可绕过 `storage.quota`** | 新增回滚 + 接线守卫 | [core#227](https://github.com/pigeonbox/core/pull/227) |
| Redis 连接错误被当致命 | core 匿名取件域 | **整个匿名取件面不可用**（DB 回源路径就在旁边） | 降级回落 DB | [core#228](https://github.com/pigeonbox/core/pull/228) |
| 铸造时 KV 写失败回滚了 DB 取件码并报错 | core 取件码铸造 | 与本域契约自相矛盾（DB 取件码已可用却报错） | 保留 DB 取件码、不阻断出码 | [core#228](https://github.com/pigeonbox/core/pull/228) |
| 铸造失败物理删除刚建好的分享行 | core 分享铸造 | 用户刚上传的分享凭空消失 | 不物理删除刚建好的分享行 | [core#228](https://github.com/pigeonbox/core/pull/228) |
| 预签名会话存储故障返回裸 error | core 预签名会话 + handler Abort 出口 | handler 兜底 30008 / HTTP 500 ⇒ 前端无法分辨「服务暂时不可用」与「参数非法」 | 改为 typed error（`10006` ⇒ **HTTP 503**），并把 handler 的 Abort 出口一并收口（原先写死 500） | [core#228](https://github.com/pigeonbox/core/pull/228) |
| 备份导出用**吞错的** `FileExists` 判定「对象不存在」 | core 备份导出 | 后端宕机时每个对象都被记成 missing、备份「成功」产出空 `objects/` ⇒ **DR 包在最需要它的时刻静默漏对象** | 改为错误可见的存在性探测（后端故障 ⇒ 导出必须失败；对象真不存在 ⇒ 仍按 missing 记录） | [core#228](https://github.com/pigeonbox/core/pull/228) |
| 下载令牌密钥的数据竞争（裸切片） | core 下载令牌密钥 | `go test -race` 报 DATA RACE | 改 `atomic.Pointer[[]byte]` | [core#229](https://github.com/pigeonbox/core/pull/229) |

## 5. 仍未关闭（外部条件与已知缺口）

**外部条件阻塞**（需真机 / 凭据 / 送审，代码侧推不动）——**2026-11-30 已按
「关闭 ≠ 验收通过」口径关单**（各单留言附具体重开条件，`external-blocked`
标签保留检索；**验收仍是欠账**，条件到位即 reopen 续做）：

- ~~[hub#240](https://github.com/pigeonbox/pigeonbox/issues/240) 真机验收与分发清单~~（关闭，非验收通过）；
- ~~[openwrt#110](https://github.com/pigeonbox/openwrt/issues/110) iStore 真机复验~~（关闭，非验收通过）；
- ~~[terramaster#99](https://github.com/pigeonbox/terramaster/issues/99) TOS 7 待凭据 + 真机~~（关闭，非验收通过）；
- ~~[ugreen#132](https://github.com/pigeonbox/ugreen/issues/132) UPK 送审 + 真机~~（关闭，非验收通过）。

**门禁口径缺陷**（判据已修，外部条件仍待）：

- **npm 漏洞门禁的判据与「可动作性」错配 ⇒ 恒红门禁** —— 原判据「有 high 就红」在
  picomatch 的 ReDoS 公告（GHSA-fc5q-39xc-vjpf，`first_patched_version=null` ⇒
  **全部已发布版本都中招、无补丁可升**，2026-11-17 进 npm 公告库）下变成**恒红**：
  恒红 = 没门禁，还会连带把生态 CI 基线闸门拖红 ⇒ **发布列车发不出车**。
  已改为分层判据（**本包有补丁可升 ⇒ 必红**；**无补丁 ⇒ 须在 `security/audit-unfixable.json`
  显式登记**（带跟踪单号 + 复核日期），未登记即判红）——
  [frontend-core#128](https://github.com/pigeonbox/frontend-core/pull/128)；
  既有负对照（immutable 钉回 5.1.5）仍判红 ⇒ 门禁牙齿未被磨掉。
  ~~[frontend-core#127](https://github.com/pigeonbox/frontend-core/issues/127)~~
  **2026-11-29 已关单**：公告**本身被上游撤回**（GHSA-fc5q-39xc-vjpf
  withdrawn_at=2026-11-18）⇒ npm audit 不再命中 ⇒ 登记死项随
  frontend-core#138 撤下、`audit-gate.sh` 实跑绿（判据可自愈的设计按预期运转）。

**已知产品缺口**（已登记在案，**未修**）：

> **2026-11-30 销账**：「远端 presign 孤儿清理扫不到对象」与「`ListRemoteObjects`
> Key 口径跨后端不一致」两条已随
> [core#243](https://github.com/pigeonbox/core/pull/243)（设计稿
> 2026-11-29-remote-orphan-recursive-list-design）修复：共享递归器 + Key 归一 +
> 删除前二次确认 + `hasRemoteKey` 收紧为逐字相等（修假绿）；3 条真后端复现
> 测试由红转绿、口径契约表驱动跨形态逐字一致。

- **SSRF 拨号期 TOCTOU** —— 端点主机名校验只做一次，存储后端连接时无拨号期复判
  ⇒ 存在 DNS 重绑定窗口；
- **WebDAV 分片合并全量进内存**且不受 `MaxWholeReadBytes` 约束
  （本轮 L3 集成用例挖出，[core#231](https://github.com/pigeonbox/core/pull/231)）；
- **WebDAV 每次写先 `MkdirAll`**（本轮 L3 集成用例挖出，[core#231](https://github.com/pigeonbox/core/pull/231)）；
- **目录配额的跨副本并发** —— 同既有账本边界，彻底收口需 DB 侧序列化点；
- **desktop 不做 N-1/N-2 脚本化升级演练** —— 安装包形态 + OS 托管数据目录；
- ~~取件通知去重读-判-写 / `SetPickupCode` 无 CAS~~ —— **2026-11-29 已修**
  （[core#241](https://github.com/pigeonbox/core/pull/241)：`ClaimNotifyWindow`
  原子认领 + 铸码 `pickup_code IS NULL` CAS + 落败方幂等收敛；L5 真并发测试
  与负对照随行）。

## 6. 6.7.0 批：把「覆盖」变成「可机器核对的覆盖」

> 6.2.0 → 6.6.0 解决了「有没有覆盖」；6.7.0 批解决「**覆盖是不是真的**」——
> 即：清单可以随便写吗？门禁会不会恒绿？触发路径到底跑不跑得到？

| 层 | 本轮收口 | 判据如何「有牙齿」 |
|---|---|---|
| L7 | 演练触发改**快照 tag push** | 原触发 `release: published` **结构性不可达**（GITHUB_TOKEN 建的 release 不触发 workflow ⇒ 8 次历史 run 全 skipped）；改后每车恰好一次，且「等产物就位」**超时响亮失败**（静默跳过 = 没门禁） |
| L7 | 兼容矩阵加「**验到哪一层**」维度（hook/artifact/device） | 同一个 `verified` 在 synology（跑真实 DSM 钩子 + 回滚点逐字比对）与 fnos（只做制品级换版）语义不同 ⇒ 不标层级就答不出「验到了多深」；值域封闭，缺 level 判红 |
| L7 | **首格 device 级真机实证** | fnos N-2 = 10.10.30.253 原地换装 6.1.0→6.6.0（跨 5 版）：三处版本自证 + 冒烟 144/0/3 + p2pcweb 令牌 sha256 跨升级逐字未变 |
| L6 | 声明式矩阵 + **AST 双向对账** + 统一注入面 | 正向（清单里的测试必须真实存在）+ 反向（命中 discovery 但未登记 ⇒ 红）+ 词表封闭 + 每类覆盖下限；**7 种坏形态负对照** |
| L5 | 三处承重缺口（先审计、只补真实缺口） | 每条用例带**真负对照**（改坏必红）：配额非原子 ⇒ 放行数 50→200；字节计数丢失 1400→140；摘掉 singleflight ⇒ DB 回源 2→40 |
| L2 | **跨版本**错误码断言（老前端 × 新契约） | 三条不变量：老前端可用 / 码号不复用 / 只增不减；**4 种坏形态负对照**；缺料判红（不让「没扫到」看起来像「扫过且通过」） |

**本轮的门禁自己抓到的真实缺口**（不是审计清单，是判据当场报的）：

- L6 矩阵**登记了 3 个并不存在的测试文件** + `storage_unreachable` 覆盖数 2 < 声明下限 3
  ⇒ 已补齐为 FI-08 / FI-12 / FI-18 三条**真实**用例（取件面不得伪装 404 /
  直传写失败不得让账本假提交 / 合并产物读路径不得伪装成空文件）；
- `RedisFixture.Up` 把 `miniredis.Restart()` 的 error 静默吞掉
  ⇒ Redis 根本没恢复时用例会「红」在错误的语义上（假绿）
  ⇒ 改为返回 error，恢复失败必须显式红。

## 7. 关联

- issue：[pigeonbox/pigeonbox#364](https://github.com/pigeonbox/pigeonbox/issues/364)（分层质量矩阵 L1–L8）
- 关联缺陷：core#151（并发不幂等，已由 core#158 修）、core#169（配额账本）
- 本轮回填 PR（hub#364 最小可交付）：core（测试①②）、hub（测试③ + 本文档）
- 本轮回填 PR（6.2.0 → 6.6.0）：
  contracts [#37](https://github.com/pigeonbox/contracts/pull/37) / [#38](https://github.com/pigeonbox/contracts/pull/38) ·
  frontend-core [#123](https://github.com/pigeonbox/frontend-core/pull/123) / [#124](https://github.com/pigeonbox/frontend-core/pull/124) /
  [#125](https://github.com/pigeonbox/frontend-core/pull/125) ·
  hub [#420](https://github.com/pigeonbox/pigeonbox/pull/420) / [#423](https://github.com/pigeonbox/pigeonbox/pull/423) ·
  core [#227](https://github.com/pigeonbox/core/pull/227) / [#228](https://github.com/pigeonbox/core/pull/228) /
  [#229](https://github.com/pigeonbox/core/pull/229) / [#230](https://github.com/pigeonbox/core/pull/230) /
  [#231](https://github.com/pigeonbox/core/pull/231) ·
  p2p [#62](https://github.com/pigeonbox/p2p/pull/62) ·
  charts [#33](https://github.com/pigeonbox/charts/pull/33)
- 本轮回填 PR（6.7.0 批）：
  hub [#440](https://github.com/pigeonbox/pigeonbox/pull/440)（演练触发 + 矩阵层级 + 真机证据）/
  [#441](https://github.com/pigeonbox/pigeonbox/pull/441)（跨版本错误码断言）/
  [#439](https://github.com/pigeonbox/pigeonbox/pull/439)（台账销账）·
  core [#234](https://github.com/pigeonbox/core/pull/234)（L6 整层 + L5 三处缺口）·
  charts [#34](https://github.com/pigeonbox/charts/pull/34)（演练脚本漂移 + 版本参数化）
- 当前主线的对外叙述：[ROADMAP.md「当前主线（2026-11-18 起：L1–L8 质量证据驱动）」](../../ROADMAP.md)；
  四批次逐条交付状态：[2026-11-14 路线稿 §8](2026-11-14-reliability-security-roadmap.md)
