# 环境变量参考（ENVIRONMENT_VARIABLES）

所有环境变量优先级高于 config.yaml（12-factor 注入方式）。命名两套并存：文档化短名（如 `PORT`）与 `PB_` 前缀全名（如 `PB_SERVER_PORT`）。各变量的三层作用与例外见下文[配置优先级](#配置优先级)。

> **前缀 `PB_`（PigeonBox 缩写）**：2026-10-08 由前身 `FCB_`（FileCodeBox）全量更名——项目尚未正式发布，做干净切换、不设 `FCB_*` 双读兼容。**若你从旧版本升级**：请将配置中的 `FCB_*` 变量名同步改为 `PB_*`（如 `FCB_SERVER_PORT`→`PB_SERVER_PORT`、`FCB_ADMIN_PASSWORD`→`PB_ADMIN_PASSWORD`），数据文件（`fileCodeBox.db`）与数据目录无需任何改动；chart 部署的 Secret 键同样由 `FCB_*` 改为 `PB_*`（升级后重建 Secret 或对齐键名）。请勿再引入 `FCB_*` 或其他前缀，以免同一部署中出现两套变量名。

## 部署编排层（docker compose / Helm）

以下变量**不进 server 进程**，由 docker compose 编排（或 chart values）消费，作用对象标注在各条：

| 变量 | 默认 | 作用层与说明 |
|---|---|---|
| `PB_IMAGE_TAG` | latest | compose 编排：server 与 frontend 两镜像同 tag（同一版本列车，一变量同钉）；生产建议钉具体版本而非 latest |
| `PB_API_PORT` | 12345 | compose 编排：对外入口端口（frontend 容器 8080 映射出来的宿主端口；server 不发布端口） |
| `PB_API_BIND` | 127.0.0.1 | compose 编排：对外入口绑定地址；`0.0.0.0` = 局域网可访问。默认仅本机回环是安全默认（防绕过反代直连） |
| `PB_HTTP_PORT` | 80 | compose 编排：仅 `--profile nginx` 启用时 nginx 反代容器的宿主端口 |
| `PB_CSP_CONNECT_SRC` | `'self'` | compose 编排：frontend 容器内 nginx 的 CSP `connect-src`（注入为 `CSP_CONNECT_SRC`）。**浏览器预签名直传**会把文件 PUT 到对象存储域名（S3/MinIO/OSS…）；默认只允许同源 ⇒ 跨域 PUT 被 CSP 拦成 violation，而 curl 冒烟完全测不出（frontend#169）。用对象存储直传时追加域名，如 `"'self' https://minio.example.com"`。⚠️ 禁止填 `*` 或裸 `http:`（等于取消该防线；门禁 `check-csp-connect-src.sh` 会拦） |
| `PB_MAX_BODY_SIZE` | 8192m | compose 编排：frontend 容器内 nginx 的 `client_max_body_size`。**这是物理防线，不是业务上限**——单文件上限由服务端 `upload.max_file_size` 决定（管理后台「上传设置」在线可配，presign init 阶段即拒超限文件，错误码 10010，零流量）。⚠️ 本值必须 **≥** 服务端 `upload.max_file_size`，否则 nginx 会先拒成 413、业务上限形同虚设（2026-10-23 真机事故：nginx 写死 1024m + 后端不限 ⇒ 3.19GiB 文件传一半被拒）。与后端业务层的 `PB_UPLOAD_SIZE` 是**两个近义名分管不同层**：本变量管 HTTP 请求体能不能过 nginx，`PB_UPLOAD_SIZE` 管后端收不收得上 |
| `PB_BASE_PATH` | 空 | compose 编排：二级路径部署前缀（如 `/filecodebox`）。一处配置同时注入 server 的 `PB_SERVER_BASE_PATH` 与 frontend 的 `PB_BASE_PATH`；两值必须一致。非空时页面入口变为 `https://host<前缀>/`，探针仍在根路径 |

## 敏感项（生产必设）

| 变量 | 说明 |
|---|---|
| `PB_JWT_SECRET` | JWT 签名密钥（全环境强制：空或已知默认值将拒绝启动，≥32 位强随机） |
| `PB_ADMIN_PASSWORD` | 首个管理员 admin 的密码。**两种运行形态行为不同**：<br>① **编排部署（compose / 官方镜像 / NAS 包装）**：入口脚本检测到本项为空时**自动切到 `/setup` 首启向导模式**（导出 `PB_DISABLE_DEFAULT_ADMIN=true`）⇒ **留空即可正常启动**，浏览器打开站点当场建号，不会播种 `admin/admin123`。<br>② **直接跑 server 二进制**（不经编排层）：生产模式下留空且库中无 admin 时后端**拒绝启动**（`ErrInsecureDefaultAdmin`，不回落弱口令）——此时须显式设 `PB_ADMIN_PASSWORD` 或 `PB_DISABLE_DEFAULT_ADMIN=true`。<br>仅在"库中无 admin 且即将创建"时校验，存量部署升级不受影响 |
| `PB_ADMIN_PASSWORD_RESET_FILE` | 一次性「管理员口令**原地**重置」文件路径（**平台层投递**，一般部署无需设置）。文件内容=新口令明文；core 启动时消费——**原地**改 bcrypt 哈希（admin 的 user id 不变 ⇒ 名下分享/API Key 不成孤儿），并把会话纪元 +1（旧 JWT 即时失效、**旧 API Key 仍可用**），消费后即删除该文件（一次性，不会把用户后来改的口令反复冲掉）。NAS 包装层（fnOS 向导/QNAP `.admin_reset` 标记）用它把新口令交给 core——**平台层不再删 users 表 admin 行** |
| `PB_DISABLE_DEFAULT_ADMIN` | 默认 false。设 `true` 跳过默认管理员创建，走 `/setup` 首启向导由访问者建号（与 `PB_ADMIN_PASSWORD` 二选一；compose 与官方镜像均已透传该变量）。作用层：core 启动引导（`bootstrap`），仅影响"是否创建首个 admin"，不影响存量账号 |
| `PB_SETUP_TOKEN` | 默认空 ⇒ **自动生成一次性令牌**（见下一行）。设任意非空值后，首启建号端点 `POST /setup` **必须携带匹配的令牌**（`X-Setup-Token` 头 / `?token=` 查询参数 / `pb_setup_token` Cookie 三选一），令牌不匹配计入**按 IP 失败锁定**（复用 `security.lockout`，Redis 共享计数）；**没带令牌不计失败**（还没提交凭据的正常流程）。作用层：core 启动引导（`bootstrap/setup_gate.go`）。**为什么需要**：未初始化的实例上，`/setup` 建号不需要登录——谁先访问谁建号（setup-race） |
| `PB_SETUP_TOKEN_AUTO` | 默认**开**（自动生成一次性首启令牌）。未初始化实例启动时自动生成一个 32 位十六进制令牌：**打印在启动日志**（含可直接打开的 `/?token=…#/setup` 链接）+ 落到数据目录 `.setup_token`（权限 600，NAS 用户不必翻日志）；首启成功后自动失效并清理。设 `0`/`false`/`off`/`no` 可关闭（回到「不要求令牌 + 启动告警」的旧行为，仅建议内网自托管）。显式 `PB_SETUP_TOKEN` 优先于自动生成 |
| `PB_DATABASE_PASSWORD` | MySQL/Postgres 密码 |
| `PB_REDIS_PASSWORD` | Redis 密码 |
| `PB_PRESIGN_SIGNING_KEY` | 预签名直传专用签名密钥（缺省复用 jwt_secret） |
| `PB_DOWNLOAD_TOKEN_SECRET` | 下载令牌（防盗链）专用签名密钥（缺省派生自 jwt_secret；独立设置可隔离泄露面，core v0.11.0 起） |

## 服务器

| 变量 | 默认 | 说明 |
|---|---|---|
| `PB_SERVER_HOST` / `HOST` | 0.0.0.0 | 监听地址 |
| `PB_SERVER_PORT` / `PORT` | 12345 | 监听端口 |
| `PB_SERVER_MODE` | release | debug / release（release 视为生产）。镜像与仓库配置模板 `server/configs/config.yaml` 默认即 release；排障时可临时改 debug |
| `PB_SERVER_BASE_URL` / `BASE_URL` | 空 | 对外访问地址（分享链接生成用） |
| `PB_SERVER_BASE_PATH` | 空 | 二级路径部署前缀（如 `/filecodebox`，空=根路径）。全站路由/静态/SPA 回退挂到该前缀；**探针不跟**（`/health` `/live` `/ready` `/readyz` `/ping` 恒在根路径）。仅启动期生效。前端容器需同值设 `PB_BASE_PATH`（compose 两者由 `.env` 的 `PB_BASE_PATH` 一处驱动）；`PB_SERVER_BASE_URL` 应同时包含该前缀（如 `https://host/filecodebox`），否则生成的分享链接缺前缀 |
| `PB_HEALTH_PORT` | 空 | 覆盖容器 HEALTHCHECK 探测端口（server#136）。空=按 `/tmp/pb-health-port`（entrypoint 写入的实际端口）→ `PB_SERVER_PORT`/`PORT` → 配置 `server.port` → `PB_DEFAULT_PORT` 解析 |
| `PB_DEFAULT_PORT` | 12345 | 镜像构建期默认端口（Dockerfile `ARG`，必须与 `server/configs/config.yaml` 的 `server.port` 一致；`EXPOSE` 与 HEALTHCHECK 默认值跟随此变量） |
| `PB_HEALTH_PORT_FILE` | `/tmp/pb-health-port` | entrypoint 写入实际监听端口的文件路径（server#136；HEALTHCHECK 读取同文件，一般无需修改） |

> 镜像 HEALTHCHECK 不再硬编码 12345：`docker run -e PB_SERVER_PORT=8080 ...` 或用 `--config` 改端口后，entrypoint 会把实际端口写入 `/tmp/pb-health-port`，健康检查自动跟随（server#136）。

## 官方 CLI（pb）与端点解析（server 仓 cmd/pb）

以下变量由官方 CLI（`pb`，含 `pb doctor`）与 p2p push 消费，绑定在 **server 仓**（此前文档门禁只扫 core 仓 ⇒ 这三个绑定无人看，pigeonbox#327）。`PB_SERVER` / `PB_API_KEY` 可来自环境变量或部署 `.env`；`PB_FRONTEND_PORT` **只在 `.env`**（编排层投递）。

| 变量 | 默认 | 说明 |
|---|---|---|
| `PB_SERVER` | `http://localhost:12345` | PigeonBox 服务地址。端点解析优先级：显式参数 > 环境变量 `PB_SERVER` > `.env` 的 `PB_SERVER` > `.env` 的 `PB_FRONTEND_PORT` > `.env` 的 `PB_API_PORT` > 默认值 |
| `PB_API_KEY` | 空 | CLI 的 API Key（管理面命令必填）。解析优先级：环境变量 > `.env` 的 `PB_API_KEY`。不提供 `--api-key` 参数（Key 不落 argv，同机 `ps` 不可见；与 p2p push 的 `PB_P2P_CODE` 同一条理由） |
| `PB_SHARE_PASSWORD` | 空 | CLI（`pb put -p -` / `pb url -p -`）读取取件密码的环境变量（server#160），避免把口令写在 argv 里暴露给 `ps` 与 shell 历史 |
| `PB_FRONTEND_PORT` | 空 | **仅 `.env`**：明文回环前端口（TLS 终结层部署下唯一能明文答话的端口）。`.env` 的 `PB_API_PORT` **可能是 TLS 端口**（明文打过去是 400）⇒ TLS 终结层部署排障时真正生效的是本变量（`pb doctor` 的排障建议指向它） |

## 数据库 / Redis

| 变量 | 默认 | 说明 |
|---|---|---|
| `PB_DATABASE_DRIVER` / `DB_TYPE` | sqlite | sqlite / mysql / postgres |
| `PB_DATABASE_DB_NAME` / `DB_NAME` | ./data/fileCodeBox.db | SQLite 文件路径或库名。⚠️ `fileCodeBox.db` 是 legacy 驼峰历史命名（镜像内置 config.yaml 写死，compose 部署以镜像配置为准），**不建议改名**——改名后进程找不到旧库会新建空库，升级现场呈现"数据丢失"假象；要与既有部署对齐，看 `data/` 下实际文件名 |
| `PB_DATABASE_HOST` / `DB_HOST` | — | MySQL/PG 主机 |
| `PB_DATABASE_PORT` / `DB_PORT` | — | MySQL/PG 端口 |
| `PB_DATABASE_USER` / `DB_USER` | — | MySQL/PG 用户名 |
| `PB_DATABASE_SSLMODE` | disable | PostgreSQL `sslmode`（`disable`/`allow`/`prefer`/`require`/`verify-ca`/`verify-full`，core#268）；云端托管 PG 建议设 `require` 或 `verify-full` |
| `PB_DATABASE_TLS` | 空 | MySQL 驱动 `tls` 参数（如 `true`/`skip-verify`/`preferred`，core#268） |
| `PB_DATABASE_AUTO_MIGRATE` | true | 是否启动时执行 GORM AutoMigrate（core#264）；`deployment.mode=public` 自动强制关闭 |
| `PB_DATABASE_MIGRATE` | false | 是否启动时执行版本化 SQL 迁移（`migrations/*.sql`，core#268 已支持 sqlite/postgres/mysql 方言翻译） |
| `PB_LOG_SQL` | false | 显式 SQL 日志排障开关（core#257）：默认 false（GORM 走 Warn 级）；置 `true` 输出 Info 级 SQL，且无论级别恒开 `ParameterizedQueries=true`（不打印分享正文、TOTP 密钥、密码哈希、配置凭据等参数值） |
| `PB_REDIS_HOST` / `REDIS_HOST` | 空 | 单机置空 = **内存模式**：匿名取件/预签名直传存进程内 TTL KV，全功能可用（重启丢失未取件映射、不跨副本共享；多副本 public/admin 置空则拒绝启动）。配了但连不上：standalone 降级内存模式并告警，public/admin 拒绝启动。⚠️ 该行为随 core 内存模式列车发布，此前版本置空 = 匿名取件不可用 |
| `PB_REDIS_PORT` / `REDIS_PORT` | 6379 | |
| `PB_REDIS_DB` / `REDIS_DB` | 0 | Redis 库号 |
| `PB_PRODUCTION` / `PRODUCTION` | false | 等价 `app.production=true`：强制校验 admin 密码/JWT 密钥等敏感项（compose 默认注入 `PB_PRODUCTION=1`） |

## 上传安全

| 变量 | 默认 | 说明 |
|---|---|---|
| `PB_OPEN_UPLOAD` / `OPEN_UPLOAD` | true | 匿名上传总开关（服务端强制执行；false 时拒绝全部匿名上传，登录用户不受影响） |
| `PB_UPLOAD_SIZE` / `UPLOAD_SIZE` | 10485760 | 单请求体上限（字节，后端业务校验，**仅普通直传通道**）。与 `PB_MAX_BODY_SIZE`（compose 编排层，frontend 反代 nginx 的 `client_max_body_size`，默认 8192m）是**两个近义名分管不同层**：直传单文件卡在本值，多文件 zip 流式下载/大请求体先卡在 nginx 层。**整文件上限**（分片/预签名通道）另有 `upload.max_file_size`（管理后台在线可配；**出厂默认 1GB**，显式 0=不限，env 通道 `PB_UPLOAD_MAX_FILE_SIZE`）——两个上限语义不同，勿混用 |
| `PB_UPLOAD_MAX_FILE_SIZE` | 1073741824（1GB） | 整文件上限（字节），`upload.max_file_size` 的 env 通道：分片/预签名/匿名登记通道在 init 与 Complete 双侧过 `CheckFileSize`（超限错误码 10010）。**出厂默认 1GB**（core#245，对齐 storage.max_size 出厂值）；显式 0=不限。⚠️ 须 ≤ `PB_MAX_BODY_SIZE`（nginx 物理防线）；与 `PB_UPLOAD_SIZE`（单请求体上限）语义不同，勿混用 |
| `PB_TEXT_MAX_BYTES` | 227328 (222KB) | 文本分享内容上限 |
| `PB_UPLOAD_ALLOWED_EXTENSIONS` | 空（黑名单模式） | 扩展名白名单，逗号分隔；非空则必须命中（未命中拒绝，含无扩展名） |
| `PB_UPLOAD_BLOCKED_EXTENSIONS` | 内置默认 | 扩展名黑名单，逗号分隔；非空覆盖内置默认，白名单命中也拦截 |
| `PB_ENABLE_MAGIC_CHECK` | true | 魔数校验（拦截改扩展名伪装的可执行文件） |
| `PB_MAGIC_CHECK_SKIP_EXTS` | 内置默认 | 魔数校验**豁免扩展名**（逗号分隔），只**追加**内置名单（`.appimage`/`.run`/`.bin` 等「扩展名对可执行/脚本内容是诚实声明」的扩展名——AppImage 按规范就是 ELF，跳过魔数校验才能上传）。⚠️ 内置豁免恒生效，此变量**不能取消**内置项；禁传某扩展名请用 `PB_UPLOAD_BLOCKED_EXTENSIONS` |
| `PB_UPLOAD_ANON_DAILY_COUNT` / `PB_UPLOAD_ANON_DAILY_BYTES` | 0（不限） | 匿名上传 per-IP 日配额（次数 / 字节） |
| `PB_UPLOAD_MAX_SAVE_SECONDS_CAP` | — | 分享保存时长上限钳制（秒）；用户提交的过期时间超过此值时按上限落库 |

## 下载

| 变量 | 默认 | 说明 |
|---|---|---|
| `PB_DOWNLOAD_S3_DIRECT` | false | s3 直下：存储后端为 s3 时，文件下载 302 到短时效预签名 GET URL（下载流量不经过服务器）。对象存储桶需配置 CORS 允许站点来源 |

> 注：旧版库内 JSON 键 `download.presign_anonymous_enabled`（非环境变量，hub#530 ③）已在启动期自动并入 `download.presign_policy`，不再提供对应环境变量。

## 安全

| 变量 | 默认 | 说明 |
|---|---|---|
| `PB_TRUSTED_PROXIES` | 空 | 可信代理 CIDR，逗号分隔（如 `10.0.0.0/8,173.245.48.0/20`）。**反代部署必填**：仅当直连对端在网段内才采信 X-Forwarded-For，否则伪造 XFF 无法绕过限流/锁定 |
| `PB_DOWNLOAD_TOKEN_ENABLED` | true | 取件下载令牌（HMAC 时间窗）强制校验 |
| `PB_LOCKOUT_ENABLED` | true | 登录/取件失败计数锁定 |
| `PB_LOCKOUT_MAX_ATTEMPTS` | 10 | 窗口内失败阈值 |
| `PB_API_TOKEN_ENABLED` | true | 用户级 API Key（`pb_sk_`）认证总开关；false 时携带 Key 的请求一律 401（紧急停用），详见 docs/API-TOKENS.md |
| `PB_API_TOKEN_PER_KEY_QPS` | 20 | 单 Key 独立限流（令牌桶，进程内）；0 = 不限 |
| `PB_API_TOKEN_PER_KEY_BURST` | 40 | 单 Key 限流桶容量；0 = 2×QPS |
| `PB_SSRF_ALLOW_PRIVATE` | false | 允许 s3/webdav 端点指向私网。**局域网 MinIO/WebDAV（飞牛 NAS）部署需设 true** |
| `PB_SECURITY_REQUIRE_ADMIN_WEBAUTHN` | false | 管理员 Passkey 强制闸（core#160）。开启后**已登记 passkey** 的管理员不再放行纯口令（返回 40012 流程信号、不计失败）；未登记 passkey 的管理员与 TOTP 兜底路径不受影响。默认 false = 存量登录语义不变；极端兜底（passkey 丢失且未开 TOTP）由运维关闸重进 |
| `PB_WEBAUTHN_RP_ID` | 空 | WebAuthn 依赖方 ID（不含 scheme/port，如 `share.example.com`）。空 = 取请求 Host 去端口现场推导；反代改写 Host/Origin 时建议显式钉死 |
| `PB_WEBAUTHN_RP_ORIGINS` | 空 | 允许的 WebAuthn 来源白名单（完整 origin，逗号分隔，如 `https://share.example.com`）。非空 = **严格白名单**（不再并入推导值）；空 = 按请求 scheme/host 与浏览器 Origin 头推导 |
| `PB_WEBAUTHN_RP_DISPLAY_NAME` | PigeonBox | 认证器 / Passkey 弹窗展示的依赖方名称 |
| `PB_CORS_ALLOW_ORIGINS` | 空 | CORS 白名单，逗号分隔 |
| `PB_ENABLE_HSTS` | 未配置 | 三态：生产模式默认 true/开发默认 false；显式 true/false 恒生效（逃生开关） |

## 限流

| 变量 | 默认 | 说明 |
|---|---|---|
| `PB_RATE_LIMIT_ENABLED` | true | 总开关 |
| `PB_RATE_LIMIT_GLOBAL_QPS` | 100 | 每 IP 全局 QPS |
| `PB_RATE_LIMIT_UPLOAD_QPS` | 10 | 上传维度 |
| `PB_RATE_LIMIT_DOWNLOAD_QPS` | 50 | 下载维度 |
| `PB_RATE_LIMIT_LOGIN_QPS` | 5 | 登录维度 |
| `PB_RATE_LIMIT_BLOCK_SECONDS` | 60 | 触发后封禁时长 |
| `PB_RATE_LIMIT_USE_REDIS` | false | Redis 固定窗口计数（多实例共享；Redis 不可用自动回退内存） |

## 通知

| 变量 | 默认 | 说明 |
|---|---|---|
| `PB_WEBHOOK_URL` | 空 | 外部 Webhook 推送地址（`notify.created` 事件 JSON POST，5s 超时，失败仅记日志） |
| `PB_TELEGRAM_BOT_TOKEN` | 空 | Telegram Bot Token（凭据，**不进日志**；与 `PB_TELEGRAM_CHAT_ID` **必须同时配**，半配在管理端保存期被拒）。目标 host 钉死 `api.telegram.org`（不可由用户输入），发送前仍过一次 SSRF 校验（纵深防御） |
| `PB_TELEGRAM_CHAT_ID` | 空 | Telegram 目标会话 ID（负数 = supergroup/channel） |
| `PB_BARK_SERVER_URL` | 空 | Bark 服务基址（如 `https://bark.example.com`；**用户自填** ⇒ 发送前**必跑** `security.ValidateEndpointURL`，私网默认被拒，自建局域网 Bark 需显式开 `security.ssrf.allow_private_networks`）。与 `PB_BARK_DEVICE_KEY` 必须同时配 |
| `PB_BARK_DEVICE_KEY` | 空 | Bark 设备 key（凭据，**不进日志**；走 `url.PathEscape` 防路径/query 注入） |
| `PB_NOTIFY_EXPIRY_REMINDER_ENABLED` | false | 分享即将过期提醒（5.5.0）：扫描「剩余有效期 ≤ 提前量」的**用户分享**，给寄件人发一次站内信（并经已配置的 webhook / SMTP / Telegram / Bark 外推）。默认**关**——这是主动打扰，与「更新检查」那种被动查询不同。匿名分享没有收件人、次数耗尽/被禁的分享不在范围；寿命本身 ≤ 提前量的「短命分享」也不提醒。一个分享只提醒一次（`file_codes.expiry_reminded_at` 条件 UPDATE 仲裁 ⇒ 多副本只有一个实例发），延期后重新武装 |
| `PB_NOTIFY_EXPIRY_REMINDER_ADVANCE_HOURS` | 24 | 提前量（小时，有效区间 **1..720**；0 取默认、越界收敛到边界）。含义是「离到期还有这么久就提醒」 |
| `PB_NOTIFY_EXPIRY_REMINDER_INTERVAL_MINUTES` | 60 | 扫描间隔（分钟，有效区间 **1..1440**；0 取默认）。与调度节拍**不是**一回事：循环固定每分钟醒一次，是否真扫由本值决定 ⇒ **改配置不必重启**（管理台保存即生效）。代价是「到期时刻 ≤ 本间隔 + 1 分钟」才可能被扫到，缩短提前量时不必同时改它 |

## AI 集成（MCP）

| 变量 | 默认 | 说明 |
|---|---|---|
| `PB_MCP_ENABLED` | true | MCP server（POST /api/v1/mcp，Streamable HTTP/JSON-RPC 2.0，默认管理员 JWT 认证；**18 个工具**覆盖上传/寄件码/预览/下载/管理/联邦，详见 docs/MCP-README.md）。请求头须带 `Accept: application/json, text/event-stream` |
| `PB_MCP_ALLOW_GUEST` | false | MCP 访客快速分享：true 时免登录可用 share_text/share_file（同网页匿名寄件限流/审核/白名单链路），登录用户 += create_request_code/preview_share，管理员全量（详见 docs/MCP-README.md「访客快速分享」） |
| `PB_MCP_MAX_FILE_SIZE` | 6291456 | MCP 单文件上传/下载上限（字节；base64 膨胀 4/3 后须低于请求体上限 max(10MB, upload.max_file_size)，超限时同步调大后者） |

## 内容审核（moderation）

| 变量 | 默认 | 说明 |
|---|---|---|
| `PB_MODERATION_ENABLED` | false | 内容审核总开关（命中处理对匿名与用户上传生效） |
| `PB_MODERATION_BLOCKED_WORDS` | 空 | 敏感词表，逗号分隔 |
| `PB_MODERATION_BLOCK_ACTION` | reject | 命中动作（当前实现为直接拒绝） |

## P2P 联邦（core v0.8.0 起；v0.19.0 起 server=对称节点）

接入 [p2p](https://github.com/pigeonbox/p2p) 联邦注册中心：本实例注册为联邦节点，口令分享可被联邦内其他节点路由解析。默认关闭。**v1.21.0（core v0.19.0）起**：联邦配置收进 SystemConfig `p2p` 段，管理后台「系统配置 → **联邦**」分区保存即**运行时热启停**（先立后破、失败回滚，非 standalone 模式拒绝且报错可见）；env/yaml 仅为首启种子，DB 配置优先。`registry_url` 留空 = 官方公共注册中心 `home.enjoye.top:56788`；`public_url` 留空 = 按站点 base_url 推断（推断结果为 0.0.0.0/空则响亮拒绝）。v1.22.0 起支持联邦实例间推送邀请（对方站点公开收件 `POST /api/v1/p2p/invite`，admin 待收/认领/推送）。

| 变量 | 默认 | 说明 |
|---|---|---|
| `PB_FEDERATION_ENABLED` | false | 联邦接入总开关（首启种子；运行时以 DB 配置为准） |
| `PB_FEDERATION_REGISTRY_URL` | 空 | p2p 注册中心地址（如 `http://registry:12346`）；留空 = 官方公共注册中心 `home.enjoye.top:56788`；支持逗号分隔多主备——写全推、读依次 failover（core v0.9.0 起）。私网地址被 SSRF 守卫拦截，确需内网注册中心设 `PB_SSRF_ALLOW_PRIVATE=true` |
| `PB_FEDERATION_PUBLIC_URL` | 空 | 本节点对外可达地址（联邦内其他节点回源取件用）；留空按站点 base_url 推断 |
| `PB_FEDERATION_NODE_KEY_PATH` | data/federation.key | Ed25519 节点私钥路径（缺失自动生成） |
| `PB_FEDERATION_MIN_ENTROPY` | 40 | 允许注册到联邦的口令最小熵（bit），低熵口令不上榜。**默认 6 位数字取件码熵远低于此，不会出站**——跨站取件请用 8 位分享码或自定义高熵码 |

::: warning 设备直传已从 PigeonBox 拆出（3.0.0）
设备直传（P2P 直传）现在是**独立应用 PigeonBeam**（信鸽直传），Box 侧不再编排直传数据面：core 的 `p2px` 域、contracts 的 9 个直传端点、MCP 直传四工具、`pb p2p` 的 5 支直传子命令、server 镜像随包 p2pc 全部移除。`SystemConfig` 的 `p2p.direct` 子段亦已删除——**存量配置里若还留着，启动日志会明确告警**「检测到陈旧配置 p2p.direct.*，已忽略；请把 registry_url 改配到 p2p.federation.registry_url」（不会静默失效）。

下面两个变量由 **NAS 三端**（fnos/qnap/openwrt）消费——它们随包带 p2pc 二进制给 PigeonBeam 用；**server 镜像与桌面端已不再使用**。其中 `PB_P2P_CODE` **另被官方 CLI `pb p2p push` 共用**（不限 NAS）。
:::

| 变量 | 默认 | 说明 |
|---|---|---|
| `PB_P2PC_PATH` | 空 | p2pc 二进制路径。留空按查找序：包内注入值 → 本 env → 可执行文件同目录/`./p2pc`/`/usr/bin/p2pc` → PATH。fnos/qnap 由服务脚本自动指向包内 p2pc；openwrt 落 `/usr/bin/p2pc` 命中候选序 |
| `PB_P2P_CODE` | 空 | p2pc `recv -` 与 `pb p2p push` 共用：从 env 读口令（argv 不留码，同机 ps 不可见）。NAS 三端的服务脚本/直传桥注入，运维/脚本手工调 p2pc / `pb p2p push` 也可用此通道 |

p2p 仓的 p2pc / p2pcweb 客户端工具另有两个环境变量（**任何形态**调 p2pc 都生效，不限 NAS 三端）：

| 变量 | 默认 | 说明 |
|---|---|---|
| `PB_P2P_REGISTRIES` | 空 | p2pc 额外注册中心（逗号分隔），与 `--registries` 旗标及 `--registry` 缺省**合并去重**后做多源 failover：按 rendezvous hashing（SHA-256(口令\|基址)）对每个口令确定性排序，两端同表同序 ⇒ 公告/解析/信道自然汇聚到同一注册中心（零协调分片），失败顺延下一节点。读取点 `p2p/internal/client/discover.go` |
| `PB_P2P_QLOG` | 空 | QUIC qlog 排障开关：非空即视为**目录**（自动创建），每条连接落一份 `server-<connID>.qlog` / `client-<connID>.qlog`（按发送/接收角色命名）。默认关（trace 有开销），排查打洞/中继问题时临时开启。读取点 `p2p/internal/client/transport.go` |

p2pc 的**直传策略**（中继回退的触发条件与延迟）另有四个环境变量——**p2pc 客户端专用**，**不是** p2pd 的配置键（决策方在客户端：回退与否由客户端的打洞结果决定，p2pd 不参与；登记进 p2pd 的配置文件键集会变成「登记了键却没人读」的死配置）：

| 变量 | 默认 | 说明 |
|---|---|---|
| `PB_P2P_DIRECT_FAST_PUNCH_BUDGET` | `1.5s` | 快打洞预算：直连尝试多久后回退中继（= 回退触发延迟）。缺省逐字等于 2026-11-15 前的硬编码行为 ⇒ 不配置时行为完全一致 |
| `PB_P2P_DIRECT_PUNCH_BUDGET` | `4s` | 长打洞兜底预算：回退路径里「没有中继可用」时的直连尝试时长 |
| `PB_P2P_DIRECT_RELAY_PROBE_TIMEOUT` | `2s` | 中继可达性探测超时：探测窗口多长算中继不可用 |
| `PB_P2P_DIRECT_RELAY_FALLBACK_ENABLED` | `true` | 是否允许回退中继（`false` = 只长打洞兜底，等同「只直连」模式）。只认白名单取值（`1/t/true/yes/y/on` 与 `0/f/false/no/n/off`），其余**折回缺省并告警**——拼错不会静默关掉回退兜底 |

时长取值口径：`800ms` / `2s` / `1.5s` 这类带单位串按 `time.ParseDuration` 解析；**不带单位的纯数字按纳秒**（与 p2pd 的 viper/cast 口径一致 ⇒ `5` = 5ns，不是 5s）。非法取值一律**钳回缺省并告警**，不阻断 p2pc 启动。读取点 `p2p/internal/directpolicy/policy.go`（该包**刻意不依赖 viper**：策略若留在带 viper 的 `internal/config`，viper 会被链进 p2pc 二进制，NAS 三端随包发的 p2pc 也一起胖）。

另：p2pd（守护进程）的全部配置键支持 `PB_P2P_<键名>` 环境变量覆盖（viper env 前缀，`.`→`_`，如 `server.port` → `PB_P2P_SERVER_PORT`，见 p2p 仓 `internal/config/config.go`）——**上面那四个 `PB_P2P_DIRECT_*` 不在其列**（客户端专用，不是 p2pd 配置键）。

PigeonBeam 三端（p2pd / p2pc / p2pc-web）的日志级别另有一个**专用**变量（p2p v0.13.0 起）：

| 变量 | 默认 | 说明 |
|---|---|---|
| `PB_P2P_LOG_LEVEL` | `info` | 三端共用的日志级别：`debug` / `info` / `warn` / `error`（大小写与首尾空白归一）。作为 p2pd `log.level` 与 p2pc / p2pc-web `--log-level` 的缺省值；**非法值启动即拒**，不静默回退（拼错零告警是 p2p#38 的教训）。读取点 p2p 仓 `internal/logx` |

p2pc 客户端的代理、设备表与局域网发现，以及 p2pd 单信道限速另有六个环境变量（p2p v0.18.0 / CLI 易用性波次起）：

| 变量 | 默认 | 说明 |
|---|---|---|
| `PB_P2P_PROXY` | 空（直连） | p2pc 受限网络代理：`socks5://[user:pass@]host:port` 或 `http://[user:pass@]host:port`（SOCKS5 带认证时要求用户名密码）。语法非法或协议不支持时**启动即拒**，不静默回落直连。读取点 `p2p/internal/client/proxy.go` |
| `PB_P2P_DEVICES_FILE` | 空 | p2pc 持久设备表路径（用于设备撤销校验/信任记录）。优先级：env > `--devices` 旗标 > 随 `--key` 目录的 `devices.json`。读取点 `p2p/internal/client/devices.go` |
| `PB_P2P_BEACON_ENABLED` | `true`（启用） | p2pc 局域网发现开关（同网段无注册中心时的配对兜底）：设为 `0` / `false` / `off` 关闭。读取点 `p2p/internal/client/client.go` |
| `PB_P2P_BEACON_PORT` | `41027` | p2pc 局域网发现 UDP 监听/广播端口（合法范围 1..65535，非法值回落缺省）。读取点 `p2p/internal/client/lan.go` |
| `PB_P2P_RELAY_MBPS_PER_CHANNEL` | `0`（不限） | p2pd 单中继信道带宽上限（Mbps，对应配置键 `relay.mbps_per_channel`）；历史别名 `PB_P2P_RELAY_MBPS` 仍兼容。读取点 `p2p/internal/config/config.go` |

## 部署模式（deployment，多副本拆分）

同一镜像三种运行模式：`standalone` 单进程全功能（默认，即历史形态）；`public` 公开面副本（可多实例横向扩容，只读配置 + 订阅管理端变更广播）；`admin` 管理面单实例（管理路由 + 后台任务 + DB 迁移 + 配置唯一写者）。public/admin 硬约束：`database.driver` 必须为 mysql/postgresql、Redis 必配（变更广播依赖）、federation 自动降级关闭（节点身份是进程级的）。详见 `docs/specs/2026-10-06-multi-replica-deployment-modes.md`。

| 变量 | 默认 | 说明 |
|---|---|---|
| `PB_DEPLOY_MODE` | standalone | 部署模式：standalone / public / admin |

## 可观测性

| 变量 | 默认 | 说明 |
|---|---|---|
| `PB_METRICS_ENABLED` | 随配置文件（镜像内置 config.yaml 为 **true**） | Prometheus 指标开关（env 未设时以 `observability.metrics.enabled` 为准；**镜像部署缺省开启**）。独立监听 `127.0.0.1:9090`（`PB_METRICS_ADDR` 可改），主端口不暴露 /metrics。注意 compose 编排**未发布 9090 端口**——compose 下接入外部 Prometheus 需自行给 server 服务加端口映射（如 `127.0.0.1:9090:9090`，仅本机抓取）或共享 network 用容器地址直抓 |
| `PB_METRICS_PATH` | /metrics | 指标路径 |

## 更新检查（update）

回答「这台机器落后了没有」，**不执行**任何升级动作（下载 / 替换二进制 / 重启归各平台打包层）。详见 `docs/specs/2026-11-06-post-4.9-lifecycle-roadmap.md` §3.1。

| 变量 | 默认 | 说明 |
|---|---|---|
| `PB_UPDATE_CHECK_ENABLED` | true | 更新检查开关（对应 `update.check_enabled`）。默认**开**：安全修复的到达率优先于一次出站请求。出站内容只有公开版本号，不含站点 id / 分享码 / 用户 / 部署模式 |
| `PB_UPDATE_ENDPOINT` | `https://api.github.com/repos/pigeonbox/pigeonbox/releases/latest` | 上游查询地址（对应 `update.endpoint`）。可指向企业内网镜像，但**必须是 https**（`localhost` 例外）；**不跟随跳转** |
| `PB_UPDATE_REPORT_URL` | 空（关闭） | **可选匿名安装分布上报**（对应 `update.report_url`；hub#385）。设为非空后，每次成功更新检查向该地址 POST 七个字段（version/platform/arch/upgrade_from/schema_version/instance_id/checked_at），不含站点域名/用户/内容；实例 ID 为数据目录下 `instance-id` 随机值，删除即重置。字段清单与隐私边界见 `docs/DIAGNOSTICS.md` |

行为要点：

- **24h 落盘缓存**（`<datapath>/update-check.json`）：缓存新鲜时不发请求。GitHub 未认证配额只有 60 次/小时，且同进程内的并发请求合并为一次出站。
- **离线 / 超时 / 上游异常一律不是故障**：`source=unknown`，或返回带 `stale` 标记的过期缓存。`pb doctor` 与维护页据此显示「未检查到」，**不报错、不改退出码**。
- 落盘失败会降级为纯内存缓存，功能不受影响。

## 定时自动备份（backup）

把「备份」从一次要记住命令、挑停机窗口的运维动作，变成**默认可以一直开着**的定时任务：按天导出、自动保留最近 N 份、失败告警但**绝不删旧包**。产出的包与离线子命令 `pigeonbox backup export` 完全同格式，可互相恢复。

| 变量 | 默认 | 说明 |
|---|---|---|
| `PB_BACKUP_ENABLED` | false | 定时备份开关（对应 `backup.enabled`）。默认**关**：它写盘（一个实例的完整对象副本），且写在哪由部署形态决定（NAS 卷 / 容器可写层 / K8s emptyDir 语义完全不同）⇒ 默认开一个新的大写入源会让升级变成风险动作。**建议开启** |
| `PB_BACKUP_DIR` | `<app.datapath>/backups` | 备份包落盘目录（对应 `backup.dir`）。相对路径按**数据目录**解析（不是进程 CWD）。要放到独立大盘就填绝对路径 |
| `PB_BACKUP_KEEP` | 7 | 保留最近多少份（对应 `backup.keep`）。`0 或负数 = 不限`（误配成 0 不会删光备份——安全方向） |
| `PB_BACKUP_AT` | `03:00` | 每日时刻，本地时区 `HH:MM`（对应 `backup.at`） |

行为要点：

- **一天一份，靠目录自证幂等**：判定条件是「目标时刻已过 + 当天目录里没有包」，不是「每隔 24h 跑一次」。后者在实例重启后会漂移——一台每天凌晨重启的机器**永远不会备份**。删掉当天的包，下一轮（10 分钟内）就会补跑。
- **先写 `.partial` 再改名**：半个包不会出现在「今天已备份」的判据里，也不会占据保留策略的名额。
- **失败绝不删旧包**：保留清理只在**成功之后**执行。磁盘不足时你会看到一条失败告警和完好的旧包，而不是「新包没成、旧包也没了」。
- **只读 `file_codes` 引用集**（含软删记录，软删分享可恢复 ⇒ 对象也要带走）。DB 引用了但磁盘上已缺失的对象**如实记进 `missing_objects`**，不让整包失败。
- 在线导出与离线导出同一套 `app/backup` 代码；DB 快照仅支持 SQLite（`VACUUM INTO`；PG/MySQL 请用 `pg_dump`/`mysqldump`）。

管理面（`/admin/backups`，需管理员）：列表 + 状态、下载单个包、**立即备份**（后台执行，接口立刻返回）。`pb doctor` 的「备份」一行会告诉你：未启用 / 从未备份 / 上次失败原因 / 最近一份距今多久。**「启用了但一份都没有」与「最近一份超过 48 小时」都会报 warn**——没备份的日子一切正常，直到需要恢复的那天。

## 站点 UI（ui）

| 变量 | 默认 | 说明 |
|---|---|---|
| `PB_UI_SHOW_ADMIN_ADDR` | true | 公开页脚是否展示管理后台入口（缺省展示；置 `false` 仅隐藏入口，`/admin` 地址始终可直达；管理后台「外观主题」页可在线改，DB 配置段优先于 env/yaml） |
| `PB_UI_EXPOSE_OPENAPI` | true | 是否公开 `/openapi.json`（false 时端点 404，前端 /api-docs 页降级；生产建议置 false 收缩侦察面） |
| `PB_UI_ADMIN_PATH` | admin | 自定义管理后台入口路径段（hash 路由；仅入口混淆、防误触与批量扫描，不构成安全边界，安全靠登录鉴权；非法字符/超长自动回退 admin；随公开配置下发） |

## 其他

`PB_DATA_PATH`（数据目录）、`PB_STORAGE_TYPE` / `PB_STORAGE_PATH`（存储后端）、`PB_STORAGE_QUOTA`（站点级全局存储配额，字节，0=不限）、`PB_USER_ALLOW_REGISTRATION`（开放注册）、`CONFIG_PATH`（配置文件路径）。

S3 兼容存储凭据/连接（v0.7.7 起，对应 `storage.s3.*` 配置键；此前文档宣称可用但映射缺失，已补齐）：`PB_STORAGE_S3_ACCESS_KEY` / `PB_STORAGE_S3_SECRET_KEY` / `PB_STORAGE_S3_ENDPOINT` / `PB_STORAGE_S3_REGION` / `PB_STORAGE_S3_BUCKET` / `PB_STORAGE_S3_USE_SSL` / `PB_STORAGE_S3_PATH_STYLE`（自建 MinIO 置 `true`）。

## 配置优先级

同一个配置键可能同时存在于三个层：env 注入、DB（`system_configs` 表，管理后台在线修改落库）、yaml/config.yaml。统一规则（2026-10-15 起，无段别例外）：

```
env  >  DB(system_configs)  >  yaml/config.yaml
```

**env 非空即恒覆盖**：每次启动从 DB 恢复托管段之后、以及管理后台每次保存之后，凡设了对应 `PB_*` 环境变量的键都会被重新施回 env 值（`core/bootstrap/env_reapply.go`）。这意味着：

- **改 env 后必须重启才生效**；运行期间管理后台对 env 托管键的修改保存后不会生效（界面会立即回显 env 值——所见即生效）。
- DB（`system_configs`）仍保留管理后台的提交意图；env 未覆盖的键按 DB → yaml 兜底。想让后台改生效，清掉对应 env 并重启。
- 存储段（`PB_STORAGE_TYPE` / `PB_STORAGE_PATH`）同规则（`restoreRuntimeStorage`，此前已是 env 恒覆盖，现推广到全部托管段：p2p 联邦/ui/上传准入/下载/通知/OIDC/API Token/本地导入）。
- 历史差异说明：此前 p2p/ui 段是"env 仅首启种子、之后 DB 优先"，与存储段规则相悖——这是本轮统一掉的段别例外；依赖"后台改完重启不被 env 打回"旧行为的部署，升级后请移除对应 env 或改在 env 层管理。

实现读点：core/bootstrap/config.go env 绑定表、core/bootstrap/env_reapply.go 重施器、core/app/config/service.go `applySystemConfigOverlayLocked`/`syncMirrorFromGlobalLocked`。

## 2026-10 能力扩展（P0-P3）

| 变量 | 默认 | 说明 |
|---|---|---|
| `PB_MODERATION_CLAMAV_ENABLED` | `false` | 文件病毒扫描总开关（clamd INSTREAM；moderation.enabled=true 时生效，fail-open） |
| `PB_MODERATION_CLAMAV_ADDR` | `localhost:3310` | clamd 地址 |
| `PB_CLAMAV_STRICT` | `false` | 扫描不可用时的失败策略（core#161）：false=fail-open 放行；true=clamd 不可达/超时/内容超 max_scan_bytes 时**拒收该次上传**并回可操作文案 |
| `PB_ADMIN_LOG_RETENTION_DAYS` | 90 | 管理端审计/传输日志保留天数（janitor 定期清理超期记录） |
| `PB_ADMIN_PICKUP_DETAIL_RETENTION_DAYS` | 30 | **取件明细**（逐条取件记录：IP/时间/交付面）留存天数，0=永久。⚠️ 与取件令牌 TTL 是两件事：令牌过期即失效，但 owner 侧的取件历史要留更久（2026-10-24 定：留存期按最重的需求定，不能跟着令牌 TTL 走）|
| `PB_SMTP_HOST` / `PB_SMTP_PORT` / `PB_SMTP_USERNAME` / `PB_SMTP_PASSWORD` / `PB_SMTP_FROM` | 空 | SMTP 邮件通知（站内信创建后对登记邮箱异步补发；port 465=隐式 TLS，587/25=STARTTLS） |
| `PB_SMTP_TLS_MODE` | `required` | SMTP 传输层安全策略（core#222）：`required`=强制 TLS（465 走隐式 TLS，其余端口**必须** STARTTLS，服务器不支持即显式报错）；`opportunistic`=机会式（465 隐式 TLS；其余明文连接、服务器支持则升级 STARTTLS；配了认证而服务器不支持 STARTTLS ⇒ 报错，绝不把凭据发到明文连接）；`implicit`=强制隐式 TLS（不看端口）；`none`=允许明文（**显式危险 opt-in**，仅用于可信内网中继，认证用无 TLS 校验的 PLAIN）。⚠️ 此前按端口猜加密（465=隐式 TLS，其余先明文）⇒ 无 STARTTLS 的内网 relay 整条发信链路恒失败且只留一行 warn ⇒ 改为显式策略；别名 `starttls`/`tls`/`plain`/`plaintext` 便于迁移旧配置 |
| `PB_OIDC_ENABLED` | `false` | OIDC 单点登录（回调 `<base_url>/api/v1/user/oidc/callback`，登录页按钮随 `/api/config` 的 `oidcEnabled` 出现） |
| `PB_OIDC_ISSUER` / `PB_OIDC_CLIENT_ID` / `PB_OIDC_CLIENT_SECRET` / `PB_OIDC_SCOPES` | 空 | OIDC 参数（scopes 默认 `openid profile email`） |
| `PB_LOCAL_IMPORT_ENABLED` | `false` | NAS 本地文件免上传导入（`POST /api/v1/user/shares/import-local`，仅登录用户） |
| `PB_LOCAL_IMPORT_ROOTS` | 空 | 允许导入的绝对目录白名单（逗号分隔，EvalSymlinks 防穿越） |

相关新端点：多文件分享 `POST /api/v1/share/multi-direct|multi-bind`、寄件码
`/api/v1/user/requests` + `/request/:token` + `/api/v1/request/:token/upload`、
多文件下载 `/share/download?code=xxx[&file=<id>]`（多文件默认流式 zip）。
