# 诊断包与安装分布（hub#385）

> 两件事，一条命令 + 一个可选开关：
> 1. **本地优先**：`pb doctor --export` 导出诊断包，离线可交给维护者解析；
> 2. **可选匿名上报**（默认关闭）：`PB_UPDATE_REPORT_URL` 指向聚合端点后，
>    每次更新检查上报七个字段，用于回答「安全修复覆盖了多少活跃实例」。

## 1. 诊断包导出

```bash
# 人读结论（原有能力）
pb doctor

# 机器读结论（原有能力）
pb doctor --json

# 诊断包：{schema, exported_at, report, diagnostics} 一次写文件
pb doctor --export ./pb-diagnostics.json

# 写标准输出（管道用；与 --json 同时用会输出两段 JSON，别混用）
pb doctor --export - > ./pb-diagnostics.json
```

信封结构（`schema` 变化才升版）：

```jsonc
{
  "schema": "1",
  "exported_at": "2026-11-16T02:00:00Z",
  "report": { "server": "...", "checks": [...], "summary": {...}, "deep": true },
  "diagnostics": {
    "version": "5.8.0",
    "platform": "linux",         // hub#385 新增
    "arch": "arm64",             // hub#385 新增
    "upgrade_from": "5.7.0",     // hub#385 新增；全新安装缺省为空
    "schema_version": "000014",  // hub#385 新增；方言相关，AutoMigrate 形态为空
    "deployment_mode": "...", "database": {...}, "storage": {...},
    "update": {...}, "backup": {...}, "moderation": {...}
  }
}
```

- 文件权限 `0600`：诊断包含运行时事实（数据目录、存储后端、站点对外地址）。
- **导出是用户主动动作**：诊断包会包含站点对外地址等事实——交不交给维护者由用户
  决定。这与下面「默认关闭、只发七个字段」的匿名上报是两种不同授权。

## 2. 可选匿名上报（默认关闭）

| 项 | 值 |
|---|---|
| 开关 | `PB_UPDATE_REPORT_URL`（配置键 `update.report_url`），**默认空 = 完全不上报** |
| 时点 | 每次**成功**的更新检查（默认 24h 一次，带缓存；失败/离线不上报） |
| 传输 | `POST application/json`，5s 超时，fire-and-forget（失败不重试、不影响任何功能） |
| 实例标识 | 数据目录下 `instance-id`（16 字节随机 hex）；**删文件即重置**，与站点/账号/内容无映射 |

上报 body 的**完整字段清单**（契约——新增字段必须先改本表）：

| 字段 | 说明 |
|---|---|
| `version` | 当前构建版本（与 `/version` 同源） |
| `platform` | `runtime.GOOS`（linux/darwin/windows） |
| `arch` | `runtime.GOARCH`（amd64/arm64/armv7…） |
| `upgrade_from` | 上一次运行的版本（全新安装为空）——升级跨度 |
| `schema_version` | 已应用的迁移版本（未启用版本化迁移时为空；按 `database.driver` 分组看） |
| `instance_id` | 安装实例随机标识（仅用于同一实例去重） |
| `checked_at` | 本次检查时间（活跃度口径） |

**明确不采集**：站点域名/对外地址、用户与账号、分享码与文件内容、部署模式、
IP（端点可能自然记录来源 IP，但这不属于 payload；自建聚合端点的访问日志策略由
运营方负责并在自己的隐私说明里写清）。

关闭方法：去掉/清空 `PB_UPDATE_REPORT_URL` 并重启；此后不再产生任何上报。
重置实例标识：删除数据目录下的 `instance-id`。

## 3. 分布聚合（维护者侧）

```bash
# 收到的上报 JSONL（一行一条）或诊断包（--export 产物）目录
python3 scripts/version_distribution.py collected/
python3 scripts/version_distribution.py --latest 5.9.0 --series 5.6.0,5.7.0,5.8.0,5.9.0 collected/
cat collected/jsonl/*.json | python3 scripts/version_distribution.py -
python3 scripts/version_distribution.py --json collected/   # 机器读
```

输出：版本分布（含「落后 N 个版本」）、平台/架构分布、版本 × 平台交叉表；
有 `instance_id` 时按实例去重（同一实例多次上报只算一次）。

口径注意：

- `schema_version` 是**方言相关**的（SQLite 与 PostgreSQL 的迁移集版本号不同源，
  见 `app/dbmigrate/format.go` 头注）⇒ 跨方言聚合时按 `database.driver` 分组；
- 「活跃实例」= 在聚合窗口内有上报的实例（上报在更新检查成功时发生）；
  没开上报的实例不会出现在分布里——分布回答「开启上报的实例里版本占比」，
  不是全网绝对数。

## 4. 请求被掐断 / 502 的现场判读（7.5.0 起，core#247）

反代（frontend 容器内 nginx）与被代理的后端对「请求没走完」各有一次可见性：

| 层 | 现场 | 说明 |
|---|---|---|
| nginx | access log 一条 `502`（或客户端收到 502） | 通用 API 块的 `proxy_read_timeout` 为 **180s**（7.5.0 起；原 60s），超过即断；`/share/download` `/chunk/` `/api/v1/presign` `/anonymous/download` 走流式块（3600s），不在此列 |
| 后端 | 日志 `http conn interrupted`（Info） | 连接层兜底（hertz 在请求体读取阶段被掐断时不进中间件链 ⇒ AccessLog 零记录）。字段：`phase`（read/write）、`ip`、`bytes_read`、`bytes_written`、`err_class`、`err`；每连接最多一行 |
| 指标 | `http_conn_interrupt_total{phase,class}` | 与日志同源计数（Prometheus）；类别值域见 `docs/SLO.md` §6.1 |

判读口径：

- **`err_class` 枚举**：`eof`（对端关闭）、`unexpected_eof`（请求/响应中途断）、
  `peer_reset`（RST）、`peer_broken_pipe`（写响应时对端已关）、`timeout`、
  `local_closed`、`other`。
- **「请求体传到一半被掐断」的特征**：`phase=read`、`err_class=eof`、`bytes_written=0`
  ——后端从未回过包、读已传了若干字节。Info 级会直接打印这一条；**回包后的空闲关闭
  只记 Debug**，避免刷屏。
- **有后端日志 ⇒ 请求确实到了后端**；只有 nginx 502 而后端无任何行（含 access log）
  ⇒ 请求死在代理层或更早（DNS/连接建立/客户端），不是后端处理问题。
- PigeonBeam 自己的三端日志与 `p2pc doctor` 见 p2p 仓 `docs/TROUBLESHOOTING.md`；
  产品自检入口仍是 `pb doctor` 与 `/admin/diagnostics`（§1）。

## 5. 相关文档

- `docs/METRICS.md`：跨仓质量看板与指标口径（issue 分类/Triage 三态）；
- `docs/SLO.md`：服务可用性 SLO 与错误预算基线；
- `docs/ENVIRONMENT_VARIABLES.md`：`PB_UPDATE_*` 全量环境变量表；
- 公开看板：<https://github.com/orgs/pigeonbox/projects/1>（诊断相关平台的
  真机验收结论登记在对应 issue 与看板 Triage 字段）。