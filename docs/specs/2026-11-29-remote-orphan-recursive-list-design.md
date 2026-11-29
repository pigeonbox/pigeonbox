# 远端 presign 孤儿清理：递归列举与 Key 口径统一（设计稿）

> 日期：2026-11-29 · 状态：待评审
> 落点仓：`core`（主）/ `hub`（文档回写）
> 关联登记：矩阵稿 [2026-11-16 分层质量矩阵 L1–L8](2026-11-16-quality-matrix-l1-l8.md) §5「已知产品缺口」
> ②「远端 presign 孤儿清理在 S3/WebDAV 后端几乎扫不到对象 ⇒ 孤儿永久泄漏」
> ⑤「`ListRemoteObjects` 的 Key 口径跨后端不一致」
> 依据：2026-11-29 对 `core` main（v0.50.0 / c9f1d22）的逐条取证。

## 1. 现象与根因

### 1.1 现象

远端存储后端（S3 兼容 / WebDAV / FTP / SFTP / OneDrive / AzBlob / HDFS）上，
后台 janitor 的 presign 孤儿清理**基本扫不到对象** ⇒ 直传残留的孤儿对象**永久泄漏**。

### 1.2 根因（两条，互相独立）

> ⚠️ **2026-11-29 实测修正（本节结论已由真后端复现测试逐条证实，见 §1.4）**：
> 根因 B 的实际后果是「**删错对象**」，**不是**「删掉活对象」——
> 裸名恰好指向存储根，而活对象在 `uploads/` 子目录下 ⇒
> **真身删不掉（孤儿永久泄漏）+ 根目录同名文件被误删（数据丢失）**。
> 初版推断「活对象被删」在真 WebDAV 上**不成立**，已按实测更正。

**根因 A：列举不递归。**

`app/presign/presign.go:906` 生成的对象 key 是**三层深**：

    uploads/YYYY/MM/DD/<uploadID><消毒后扩展名>

而 `storage/storage.go:419` 的 `ListRemoteObjects` 注释写着「递归」，
实际实现是 `op.List(ctx, prefix)` 单次调用 ⇒ 只拿到**第一层目录项**：

| 后端 | `List` 实现 | 是否递归 | 返回的 Key 形态 |
|---|---|---|---|
| S3 (minio) | `ListObjects{Recursive: false}` | ✗ | 相对 prefix 的路径 |
| AzBlob | `listAll` 后取首段 `seg` | ✗ | 首段 |
| WebDAV | `client.ReadDir` | ✗ | **裸目录项名** `fi.Name()` |
| FTP | `conn.List` | ✗ | **裸目录项名** |
| SFTP | `cli.ReadDir` | ✗ | **裸目录项名** |
| OneDrive | `/children` | ✗ | **裸目录项名** |
| HDFS | `LISTSTATUS` | ✗ | `PathSuffix`（单层相对） |

⇒ 扫 `uploads/` 只见到 `2026/` 一个目录项，被 `md.IsDir` 过滤掉 ⇒ **返回空集**。

**根因 B：Key 口径跨后端不一致 ⇒ 活对象被判成孤儿、删错对象。**

`app/admin/janitor.go:385` 构造引用集时用的是**完整相对路径**：

    referenced[filepath.ToSlash(filepath.Clean(p))] = true     // p = "uploads/2026/11/29/abc.bin"

而比对时只做：

    if referenced[strings.TrimSuffix(o.Key, "/")] { continue }   // o.Key 可能是 "abc.bin"

对 WebDAV/FTP/SFTP/OneDrive，`o.Key` 是**裸目录项名** ⇒ 与引用集永远对不上 ⇒
**有 DB 引用的活对象被判成孤儿** ⇒ `CleanRemotePresignOrphans` 拿裸名去
`DeleteFile`（`app/admin/janitor.go:325`）⇒ 删的是**根目录下的同名文件**，
不是 `uploads/YYYY/MM/DD/` 下的真身。

两条叠加：真身删不掉（Key 错位）+ 根目录同名文件被误删（数据丢失风险）。

### 1.3 实测证据（2026-11-29，真 WebDAV + 真 sqlite DB）

复现测试已落在 core worktree（`storage/orphan_recursive_repro_test.go`
+ `app/admin/orphan_janitor_e2e_repro_test.go`），三条判据当前**必红**：

| 复现用例 | 实测输出 | 证实 |
|---|---|---|
| `TestRepro_ListRemoteObjects_MissesDeepKeys` | 写入 `uploads/2026/11/29/repro-deep-object.bin`（磁盘确认存在）⇒ 列举返回 **0 条** | 根因 A：三层深对象扫不到 |
| `TestRepro_ListRemoteObjects_KeyIsFullRelativePath` | 返回 `Key="shallow.bin"`（期望 `uploads/shallow.bin`） | 根因 B：Key 是裸名 |
| `TestRepro_Janitor_DeletesWrongObject` | 删除数 1；日志 `delete failed key="orphan.bin" err="文件不存在"`；**根目录 `shallow.bin` 消失**，真孤儿 `uploads/orphan.bin` 仍在 | 根因 B 后果：误删 + 泄漏 |

**变异验证**（三件事均成立）：

1. 变异体（临时把 WebDAV `List` 的 Path 改为 `path.Join(key, fi.Name())`）**编译通过**；
2. 注入后 e2e 断言**转绿** ⇒ 断言有牙齿、修复方向正确；
3. **还原复跑仍红** ⇒ 缺陷态稳定复现。

**既有基线未被破坏**：`app/admin` 既有 5 个孤儿测试（含
`TestCleanRemotePresignOrphans_NeverDeletesReferencedObject`）**全绿**
⇒ 假绿成因坐实：**桩口径统一所以绿，真后端口径不一致所以红**。

### 1.4 为什么现有门禁没抓到（假绿形态）

- `app/admin/janitor_orphan_test.go` 四个用例全部用 `remoteStorageStub`——
  **桩返回统一 Key 口径**（全是完整相对路径），与真实驱动的分歧正好相反。
- `storage/remote_integration_common_test.go` 的 `hasRemoteKey` 辅助函数
  **显式兼容三种口径**（`o.Key == key || o.Key == base || HasSuffix(o.Key, "/"+base)`），
  于是真后端集成用例也判绿。
- ⇒ **判据本身把「口径不一致」当合法** ⇒ 缺口对门禁隐形。

## 2. 目标与非目标

### 目标

1. `ListRemoteObjects` 对远端后端**递归**列举 `prefix` 下全部后代对象。
2. 返回的 `Key` **一律是相对存储根的完整相对路径**（`uploads/2026/11/29/abc.bin`），
   分隔符恒为 `/`，无前导 `/`，无尾 `/`。
3. 孤儿判定与删除**用同一个 key** ⇒ 被判孤儿的对象就是被删的那个对象。
4. **活对象绝不被删**（新增真后端断言钉住）。
5. 修掉假绿：门禁的判据形态必须能区分「真递归 + 统一口径」与「桩式假绿」。

### 非目标（本轮明确不做）

- 不改任何后端的**写入**路径语义（含 WebDAV 每次写先 `MkdirAll` 的冗余，
  矩阵稿 §5 ④ 单列一条，不混入本轮）。
- 不改 `ReconcileOrphans`（本地磁盘对账）路径。
- 不动目录配额的跨副本并发（已由 core#241 `UnderQuotaGateTx` 解决）。
- 不改 presign 的 key 生成规则（`uploads/YYYY/MM/DD/` 保持不变）。
- 不做 OneDrive/FTP/HDFS 的真后端集成环境（无凭据/无服务）⇒ 这三个后端
  以**共享的递归器 + 口径归一器**实现，由 S3(RustFS) 与 WebDAV 真服务**两条真链路**
  覆盖同一份共享逻辑。

## 3. 设计

### 3.1 分层

    storage/opendal/recursive.go   ← 新增：递归器 + Key 归一器（共享逻辑）
    storage/opendal/<driver>.go    ← 各驱动 List 改为「单层原语」+ 交给递归器
    storage/storage.go:419          ← ListRemoteObjects 口径不变（已是完整相对路径）

**不变量 1（单层原语）**：每个驱动的 `List(ctx, key)` 只负责列出**直接子项**，
并返回**相对于该 key 的子项名**（不含 key 前缀）。这是现状语义，保持不变。

**不变量 2（递归在聚合层）**：递归由 `opendal` 包的共享递归器完成，
下钻时把「父 key + 子项名」拼成完整相对路径再传给下一层。

**不变量 3（Key 口径）**：递归器产出的每个 `Metadata.Path` 恒为
**相对存储根的完整相对路径**，`/` 分隔，无前导/尾随 `/`。
⇒ `ListRemoteObjects` 直接透传 `md.Path` 即可（现在就是 `md.Path`）。

### 3.2 递归器

    // recursiveList 递归列举 prefix 下全部后代对象（不含目录项）。
    // 驱动只提供单层原语；本函数负责下钻与 key 拼接。
    func recursiveList(
        ctx context.Context,
        listOne func(ctx context.Context, key string) ([]*Metadata, error),
        prefix string,
    ) ([]*Metadata, error)

语义：

- `listOne(ctx, prefix)` 返回 `prefix` 的**直接子项**（可能含目录项）。
- 对每个子项：
  - `IsDir == true` ⇒ 递归下钻 `listOne(ctx, joinKey(prefix, name))`，
    并把下钻结果的 `Path` 前缀补成完整路径；
  - `IsDir == false` ⇒ 产出 `Metadata{Path: joinKey(prefix, name), ...}`。
- **目录项本身不产出**（与 `ListRemoteObjects` 现有 `md.IsDir` 过滤语义一致）。
- **深度上限**：`maxListDepth = 16`（真实 key 深度是 3）⇒ 防病态后端导致无限下钻。
- **对象数上限**：`maxListObjects = 100000` ⇒ 超出即报错，**不静默截断**
  （截断 = 半个清理 = 比不清理更危险：漏判的那半会变成"已扫过"的假象）。
- **并发**：串行下钻（列举本身有分页成本，串行足够；避免对后端放大并发压力）。

### 3.3 各驱动改造

| 后端 | 单层原语（现状） | 改造要点 |
|---|---|---|
| S3 | `ListObjects{Recursive:false}` | **改用 `Recursive:true`**——S3 原生递归，直接产出全量 key，无需下钻；仍走递归器以保持 key 归一逻辑单一路径 |
| AzBlob | `listAll` 已全量分页 | 同 S3：`listAll` 已是全量，改造为「产出完整相对路径 + 过滤目录项」 |
| SFTP | `cli.ReadDir` | 换 `cli.Walk()`（原生递归），或保留 `ReadDir` + 递归器下钻 |
| WebDAV | `client.ReadDir` | **gowebdav v0.13.0 无 `Walk`** ⇒ 保留 `ReadDir` + 递归器下钻 |
| FTP | `conn.List` | **无递归 API** ⇒ `ReadDir` 式下钻 |
| OneDrive | `/children` | `itemPath(key)` 可拼子路径 ⇒ 下钻 |
| HDFS | `LISTSTATUS` | `PathSuffix` 可拼子路径 ⇒ 下钻 |

**S3 / AzBlob 走「原生全量」路径，其余走「递归器下钻」路径**——
但**两条路径最终都过同一个 key 归一器**，保证口径唯一。

### 3.4 Key 归一

    // normalizeRemoteKey 归一远端对象 key：相对存储根的完整相对路径，"/" 分隔。
    func normalizeRemoteKey(prefix, name string) string

规则：

- `prefix` 与 `name` 用 `path.Join`（**不是** `filepath.Join`）拼接 ⇒ 恒 `/` 分隔，
  与 `app/admin/janitor.go:385` 的 `filepath.ToSlash(filepath.Clean(p))` 对齐。
- 结果去掉前导 `/`（`path.Join` 已保证）与尾随 `/`（`TrimSuffix`）。
- 空名（`path.Base(o.Key) == ""`，janitor 已有的防御）⇒ 跳过。

### 3.5 janitor 侧对齐

`app/admin/janitor.go` 的引用集与比对**已经是完整相对路径口径**
（`filepath.Clean + ToSlash`）⇒ **无需改判定逻辑**，只需保证 `o.Key` 口径对齐。

但 `referenced` 集合的构造用的是 `filepath.Clean`（在 Linux 上等同 `path.Clean`），
为跨平台一致，改用 `path.Clean`（唯一例外：本地后端路径分隔符由 `filepath` 处理，
而**远端** key 恒 `/` ⇒ 用 `path` 是正确的）。

### 3.6 删��安全性（新增不变量）

删除时必须用**与扫描相同的 key**。当前实现已是 `DeleteFile(ctx, key)`
（`o.Key` 原样）⇒ 只要口径统一即自动成立。

**新增硬闸**：删除前二次确认该 key 不在引用集（防口径回归）：

    // 扫描阶段返回的 key 与删除阶段使用的 key 必须逐字一致 ⇒ 由「口径唯一」保证。
    // 额外防线：删除前再查一次引用集，命中则跳过（fail-safe：宁可漏删，不可误删）。

## 4. 验收判据

### 4.1 真后端集成用例（核心证据）

沿用 `core#231` 已有的 L3 集成基础设施：

- **S3** ⇒ **RustFS 真后端**（MinIO 兼容；**不是** MinIO 容器——2026-11-18 实测
  MinIO 官方三条分发路径均不可匿名获取，继续钉 MinIO 容器只会让这一步恒红；
  RustFS 的 GitHub Release 资产带官方 sha256 ⇒ 可完全钉版）。
- **WebDAV** ⇒ **进程内真服务**（已存在）。

逐层断言（三层深 key）：

| # | 判据 | 改坏必红 |
|---|---|---|
| ① | 三层深 key（`uploads/2026/11/29/a.bin`）能被列举到 | 列举退回单层 ⇒ 红 |
| ② | 返回的 `Key` 恒为完整相对路径（无前导/尾随 `/`，`/` 分隔） | 退化为裸文件名 ⇒ 红 |
| ③ | 有 DB 引用的活对象**不被判为孤儿、不被删** | 口径错位 ⇒ 红 |
| ④ | 根目录下存在同名文件时，孤儿清理**不删它**（专测误删面） | 删除用错 key ⇒ 红 |
| ⑤ | 无引用的孤儿被扫到且**被真删**（真后端上验证删除生效，不只是返回 key） | 只扫不删 ⇒ 红 |
| ⑥ | 宽限期内的对象**保留** | 宽限失效 ⇒ 红 |

### 4.2 桩层单元测试（口径契约）

新增**跨后端口径归一**的表驱动用例：对每个后端的单层原语喂**同构**输入，
断言经递归器 + 归一器产出的 `Key` **逐字相同**。
⇒ 后端之间口径再漂移即红。

### 4.3 门禁（防回归）

新增一条 **AST/行为级门禁**：断言 `ListRemoteObjects` 的结果**键集**与
真后端集成用例写入的**键集**逐字相等（不只是"包含"）。

**并且**：修正 `hasRemoteKey` 这类「兼容多口径」的辅助函数——
把「多种形态都算命中」改成「**必须**命中完整相对路径形态」，
使桩式假绿不再可能（口径漂移 ⇒ 既有集成用例直接红）。

### 4.4 负对照（变异验证）

按「变异体编译通过 + 红在断言 + 还原复跑绿」三件事自证：

| 变异 | 期望红处 |
|---|---|
| 递归器深度上限改 1 | 判据 ① |
| 归一器去掉 `path.Join`（改 `+`） | 判据 ② |
| janitor 比对改回裸名比对 | 判据 ③ |
| 删除前二次确认去掉 | 判据 ④ |
| 宽限期改 0 | 判据 ⑥ |

## 5. 文档回写（与代码同批）

| 文件 | 改什么 |
|---|---|
| `docs/specs/2026-11-16-quality-matrix-l1-l8.md` §5 | ②⑤ 两条按本轮结果改写（修完即销账，写明证据 PR）；**并订正已过期的 ①③④⑥⑧⑨ 五条**（已随 core#164/#241 修掉，台账落后于代码） |
| `docs/specs/2026-11-16-quality-matrix-l1-l8.md` §1 表 | L3/L6 行的「已知缺口」列同步更新 |
| `ROADMAP.md` | 回写 6.8.0 / 6.9.0 / 6.10.0 / 6.11.0 **四趟车交付**（当前完全停在 6.7.0）；修 `ROADMAP.md:325-328` 与同文件 353/358/361 行的自相矛盾（自称"没有更新检查和定时备份"，实际 5.0.0/5.1.0 已发货） |
| `Makefile:147` | 「五道闸」→「六道闸」（`preflight.go:1` 已是六道） |
| 工作区 `AGENTS.md` | 版本矩阵回写 6.11.0（core v0.50.0 / frontend-core v0.25.0 / p2p v0.11.0 / contracts v0.26.0）——**工作区文件不入库**，按既有纪律人工同步 |

## 6. 风险与边界

| 风险 | 处置 |
|---|---|
| 递归列举对后端压力大（大桶） | 深度上限 16 + 对象数上限 100000 + 超出即报错不截断；janitor 是 24h 周期任务 |
| 误删活对象 | 三重防线：口径唯一 + 引用集比对 + 删除前二次确认 |
| 递归下钻遇到超大目录树 | 深度上限拦截 |
| 后端列举本身报错（权限/网络） | **向上抛错**，不静默返回空集（当前 `ScanRemotePresignOrphans` 已向上抛；`hdfs.go:248` 已把 404 归一为空集） |
| 改动 7 个驱动 ⇒ 回归面宽 | 每个驱动一条口径归一表驱动用例 + 共享递归器 ⇒ 逻辑集中，差异只在单层原语 |
| 无凭据的后端（OneDrive/FTP/HDFS）无真后端 | 共享逻辑由 S3+WebDAV 两条真链路覆盖；三个后端由桩层口径用例覆盖 |

## 7. 落点与流程

1. 本设计稿评审通过 ⇒ 落 `core` 仓（worktree `.wt/core-orphan-recursion`），
   分支 `feat/remote-orphan-recursive-list`。
2. 先写**复现测试**（判据 ①③④ 当前必红）⇒ 再改实现 ⇒ 复跑绿。
3. 负对照自证（§4.4）。
4. 文档回写另起一个 PR（hub 仓），与代码 PR 同批落。
5. 走列车：`make train TRAIN=6.12.0`（库线 core/frontend-core 需先抬版本并打 tag）。

## 8. 未决

- `desktop 不做 N-1/N-2 脚本化升级演练`（矩阵稿 §5 ⑦）——外部条件，本轮不动。
- `WebDAV 每次写先 MkdirAll`（§5 ④）——本轮不动，另列一条。
