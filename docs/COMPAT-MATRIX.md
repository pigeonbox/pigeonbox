# 跨平台升级兼容矩阵（pigeonbox#386）

> 机器可读真相源：`release/compat-matrix.json`。
> 一览命令：`trainctl compat`（红灯/缺口/未验计数 + 平台 × 跨度表）。
> 发车闸：`trainctl preflight` 的第六道闸——**红灯格点与缺格拒绝发车**，
> 未验只报黄（诚实登记即可发车）。

## 为什么要这张表

六平台适配仓（fnOS / OpenWrt+iStoreOS / Synology DSM / QNAP QTS / UGREEN UGOS /
TeraMaster TOS）+ desktop 的升级路径、数据布局、包格式各不相同。此前验证靠发版时
逐仓真机冒烟，结论散落在 issue 与发布说明里 ⇒ **「谁验过哪条路径、哪些跨度根本
没人走过」无法回答**。

矩阵把「验过 / 没验过 / 验出问题 / 不适用」变成一等状态：没验过的格点必须**显式
登记为 `unverified`**——从表里消失比红灯更危险（缺口看不见，红灯至少有人负责）。

## 维度

| 维度 | 取值 |
|---|---|
| 平台 | `train.yaml` 的 `terminal.<name>.tag` 清单（与列车单源）：desktop / fnos / openwrt / qnap / synology / terramaster / ugreen |
| 版本跨度 | `N-1`（相邻版）/ `N-2`（至少隔一版）/ `major-cross`（跨大版本） |
| 架构 | `amd64` / `arm64` / `armv7`（格点内声明覆盖集合） |
| 部署形态 | `native`（NAS 原生包）/ `compose` / `k8s` |
| 跨度声明 | `from` / `to`（产品版本 `X.Y.Z`，不带 v）＝**实际验过的跨度**（schema 2 起；`verified`/`failed` 必填） |
| **验证层级** | `hook` / `artifact` / `device`（**每格必填**，见下节） |

> ⚠️ **`N-1` / `N-2` 是相对「当前车」的相对跨度，不是固定版本号。**
> 当前车 N=6.8.0 时 N-1=6.7.0、N-2=6.6.0；发到 6.9.0 后同一格分别指 6.8.0 / 6.7.0。
> ⇒ **发新车会让旧证据的跨度语义整体漂移**：一格写着「6.5.0→6.6.0」的 `verified`
> 证据，到 N=6.8.0 时已不覆盖它该覆盖的路径。
> ⇒ 回写或复核证据时**必须核对跨度与当前车对齐**。
>
> **schema 2 起（2026-11-18）跨度已结构化并机判**：每格可写 `from` / `to`（产品版本
> `X.Y.Z`，不带 v 前缀）＝**实际验过的跨度**。`compat --check` 现在判：
>
> ① `verified` / `failed` 格点**必填** from/to（没有跨度声明就没有可核对的跨度主张）；
> ② **跨度类别 ↔ 实际距离一致**：`N-1` = 同大版本内相邻 minor、`N-2` = 同大版本内**至少**隔一个
>    minor（差 ≥ 2；车次跳号时按实际已发车次登记——7.1.0 作废后，相对 7.3.0 的 N-2 是 `7.0.0→7.3.0`，
>    演练正是按已发车次表取旧车次）、
>    `major-cross` = 跨大版本（`N-1`/`N-2` 跨大版本 ⇒ 判红，要求改登记为 `major-cross`）；
> ③ `from` 必早于 `to`（方向倒置 ⇒ 判红）；
> ④ **相对当前车**：`to` 晚于当前车 ⇒ **判红**（证据不可能覆盖尚未发车的版本 ⇒ 假绿）；
>    `to` 停在更早版本 ⇒ **报黄**（陈旧：发车后的演练尚未跑完，需刷新，但不阻断发车）。
>
> ⇒ 「标 N-1、证据其实跨了两版」这类错位（实测 synology 两格出现过）从此**机判**，不再靠人读文本。

每个格点至少一条可执行验收路径：**安装 → 首次分享 → 升级 → 取件 → 回滚**，
结果（耗时 / 失败点）写进 `evidence`；失败还要写 `repro`（最小复现步骤，
进下一次回归）。

## 验到了哪一层（`level`，hub#670）

同一个 `verified` 在不同平台上**语义差一个量级**：synology 的 verified 是
「跑过产物自带的 DSM 升级钩子 + 回滚点与升级前的库逐字一致」，
fnos/ugreen/terramaster 的 verified 只能到「制品级换版（数据未变 + 版本已更新）」
——它们没有可隔离执行的钩子。所以矩阵每格必须带 `level`（**值域封闭三档**）：

| `level` | 含义 | 覆盖到的断言 | 典型平台 |
|---|---|---|---|
| `hook` | **钩子级**：跑产物自带的**真实升级钩子** + 回滚点逐字比对 | 数据未变 + 版本已更新 + **回滚点在位且逐字一致** | synology / qnap / openwrt |
| `artifact` | **制品级**：只做制品级换版（解包/覆盖），**不跑钩子** | 数据未变 + 版本已更新（**无回滚点断言**） | fnos / ugreen / terramaster |
| `device` | **真机级**：真实设备/系统上装→用→升级→回滚全流程 | 上述全部 + 平台运行时行为 | desktop（只能真机）；fnos 的人工原地换装 |

深度序（断言覆盖面）：`artifact` < `hook` < `device`。

**登记口径**：

- `verified` ⇒ `level` = **实际验到的层级**（可以高于该平台的机械上限：
  fnos N-1 是人工在真机上换装 ⇒ `device`）；
- `failed` ⇒ `level` = **失败被观察到的层级**；
- `unverified` ⇒ `level` = **该格点计划验的层级** = 该平台当前**机械可达**的上限
  （desktop 没有机械路径 ⇒ `device`）。

演练脚本 `scripts/upgrade-drill.sh` 每格打印机器可读的同一口径结论
（`DRILL_LEVEL platform=<plat> level=<hook|artifact>`），
**但矩阵不由演练自动回写**——矩阵仍是人工按证据登记。

## 状态语义（判据）

| 状态 | 含义 | 判定 |
|---|---|---|
| `verified` | 验过且通过 | **必须**带 `level`（验到了哪一层）+ `evidence`（issue/PR/run 链接） |
| `failed` | 验出失败 | **必须**带 `evidence` + `repro`（最小复现步骤）；发车闸判红 |
| `unverified` | 从未验证 | 必须是显式登记（缺格判红）；发车闸报黄不阻断 |
| `unsupported` | 该平台该跨度整体不适用 | `arches` 可空；需在 evidence 说明理由 |

为什么 `unverified` 不判红：要求「全绿」才能发车，在矩阵刚建立时等价于永远发
不了车——那会逼人填假绿。诚实登记 + 缺口判红，才是可持续的口径。

## 当前矩阵（2026-12-05，当前车 7.7.0）

| 平台 | N-1 | N-2 | major-cross |
|---|---|---|---|
| desktop | ✅ device | ✅ device | ✅ device |
| fnos | ✅ artifact | ✅ artifact | ✅ artifact |
| openwrt | ✅ hook | ✅ hook | ✅ hook |
| qnap | ✅ hook | ✅ hook | ✅ hook |
| synology | ✅ hook | ✅ hook | ✅ hook |
| terramaster | ✅ artifact | ✅ artifact | ✅ artifact |
| ugreen | ✅ artifact | ✅ artifact | ✅ artifact |

> 当前车 7.7.0。六个演练平台的 N-1（`7.6.0→7.7.0`）与 N-2（`7.5.0→7.7.0`）证据取自
> tag push 触发的 hub 升级演练 run 47522127460；major-cross（`6.11.0→7.7.0`）取自
> `--from 6.11.0` 的 run 47522193638。desktop 三格 2026-12-05 已做 device 级真机取证
> （macOS arm64：装 from 版→配置服务器地址并加载 Web UI→升级 desktop-v7.7.0→回滚，
> 数据目录 `config.json`/`pickup.json` 指纹逐字未变；amd64 dmg 未在本机实测，
> `arches` 收窄为 arm64）。

图例：✅ verified · ❌ failed · ⬜ unverified · — unsupported；
层级：hook=钩子级 · artifact=制品级 · device=真机级。
（本表以 `trainctl compat --markdown` 的输出为准，手改不落盘。）

## 证据从哪来（`level` 三档的取证手段）

`level` 是**证据强度**，不是平台属性：同一平台在不同跨度上可以取到不同强度的证据。

| level | 取证手段 | 判什么 |
|---|---|---|
| `hook` | 制品级升级演练实跑（`scripts/upgrade-drill.sh`，真实包 + 平台自带升级钩子） | 业务数据逐字未变 + 版本已更新 + 回滚点在位且逐字一致 |
| `artifact` | 同上演练，但该平台是 compose 编排壳、**没有隔离可跑的钩子** ⇒ 验到制品级（解包/换版/数据未变/版本已更新） | 同上，去掉回滚点断言 |
| `device` | 真机：NAS 原生包**原地换装**（含应用中心注册表、网关能力、随包组件的真实版本）或桌面客户端真机安装 | 端到端可用 + 数据零丢失 + 跨升级不变量逐字未变 |

⚠️ **按演练登记时，`arches` 只声明实际演练到的变体**：演练对每个平台只取产物计划里**首个匹配**
的产物（qnap ⇒ `arm_64`、openwrt ⇒ `aarch64_cortex-a53`；fnos 是双架构合一包、synology 是 noarch、
ugreen / terramaster 是架构无关的编排壳）⇒ 分架构打包的平台，没演练到的变体不能跟着登记为已覆盖。
同理 `level` 以演练自己打印的 `DRILL_LEVEL` 为准：fnos / ugreen / terramaster 没有隔离可跑的钩子，
登记为 `artifact`（2026-12-05 更正了此前误登的 `hook`）。

演练的触发与覆盖面见 [`upgrade-matrix.md`](upgrade-matrix.md)；device 级的真机
流程与坑位见各平台仓（fnOS 的换装脚本在 `fnos/scripts/upgrade-inplace.sh`）。

⚠️ **fnOS 真机三坑**（2026-11-18 真机实录）：

1. **启停必须走 `appcenter-cli` 框架托管**（`stop`/`start`）——手工拉起进程拿不到
   `TRIM_APPDEST`/`TRIM_API_TOKEN` ⇒ `capabilities` 回报 `gateway=false/sso=false`
   ⇒ 统一网关免登录**静默失效**，而退出码与 `/version` 自证全绿；
2. **验收脚本必须以 root 跑**——非 root 时 `appcenter-cli list` 读不到应用中心注册表
   ⇒「注册表版本」那条**假红**（同一脚本 root 下是绿的）；
3. **换装脚本要连 `third_party/shellkit` 一起拷到设备**——6.8.0 版的
   `upgrade-inplace.sh` 会硬检查它，缺库直接退出。

## 怎么登记一条结果

1. 在真机（或对应平台环境）按「安装 → 首次分享 → 升级 → 取件 → 回滚」走完；
2. 编辑 `release/compat-matrix.json` 对应格点（**`level` 必填**）：
   - 通过：`status: "verified"` + `level`（验到了哪一层）+ `evidence`（issue/PR/run 链接）+ `updated`；
   - 失败：`status: "failed"` + `level` + `evidence` + `repro`（最小步骤）+ `updated`；
   - 不适用：`status: "unsupported"` + `level` + `evidence` 写理由；
3. 本地验证：`cd release/trainctl && go run . compat --check`（红灯/缺格非零退出）；
4. 随 PR 提交。**同一平台同一跨度可以有多条格点**（不同架构/部署形态），
   一屏聚合显示最坏状态（绿不能盖住红）。

> `evidence` 里请**写清实际走过的版本跨度**（如 `6.7.0→6.8.0`）与证据出处
> （issue / PR / run 链接）——跨度相对当前车会漂移，写清跨度才能在下一车核对
> 「这格还覆盖得住吗」。

## 命令

```bash
cd release/trainctl
go run . compat              # 一屏：计数 + 平台×跨度表（带层级）+ 层级分布 + 红灯格点复现清单
go run . compat --check      # 红灯/缺口/矩阵不自洽 ⇒ exit 1；未验 ⇒ 黄（exit 0）
go run . compat --markdown   # 渲染 Markdown 表（带层级，贴 docs / 发布说明）
go run . preflight TRAIN=x.y.z   # 发车六道闸（第六道 = 本矩阵）
```

> 跨大版本格点（major-cross）的证据用演练的显式旧车次入口产出：
> `bash scripts/upgrade-drill.sh --train <当前车> --from <旧车次>`（drill 默认只自动跑
> N-1/N-2；跑法与 workflow 参数见 [upgrade-matrix.md](upgrade-matrix.md) §5）。

判红口径（`--check` 与发车闸同源）：矩阵**不自洽**（含 `level` 缺失/越界）
⇒ 判红；红灯格点 ⇒ 判红；缺格 ⇒ 判红；`unverified` ⇒ 只报黄。

CI：`.github/workflows/ci.yml` 的 trainctl job 跑 `compat --check`（自洽 +
无红灯），矩阵文件改坏即红。

## 与其它门禁的关系

- **#365/平台能力契约**：能力声明回答「平台声明支持什么」，本矩阵回答
  「哪些升级路径真的验过」——声明与验收背书互补；
- **#240 生态债清单**：真机验收项的**结果**逐渐迁入矩阵（清单继续做总览）；
- **charts HA 演练**（见 [pigeonbox/charts 仓](https://github.com/pigeonbox/charts)）：部署形态为 `k8s` 的格点可用
  演练脚本作为证据来源。