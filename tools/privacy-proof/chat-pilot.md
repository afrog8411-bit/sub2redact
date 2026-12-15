# Sub2Redact 独立部署与验收

从本仓根目录使用 Compose 2.24.4 以上版本。核对容器名 sub2redact-gateway、sub2redact-postgres、sub2redact-redis 及回环端口 18080 未占用。基础 Compose 默认引用上游镜像，必须同时加载第二份配置。

## 准备独立环境

为新站点单独准备权限为 `0600` 的环境文件。不要在共享终端打印配置或把文件提交到 Git。

| 变量 | 设置方式 |
| --- | --- |
| `POSTGRES_PASSWORD`、`REDIS_PASSWORD`、`JWT_SECRET` | 分别生成独立高强度随机值，保留并备份。不要沿用其他站点的配置。 |
| `TOTP_ENCRYPTION_KEY` | 32 字节随机数的 64 位十六进制表示，可由 `openssl rand -hex 32` 生成。已有站点保留原密钥，所有副本和回滚实例保持一致。 |
| `ADMIN_EMAIL`、`ADMIN_PASSWORD` | 设置管理员初始登录凭据。不要让自动安装在日志中输出临时生成的密码。 |
| `SUB2REDACT_COMMIT` | 从干净源码构建时填写 `git rev-parse HEAD` 的完整值，便于定位代码。缺失时公开页不能核实对应提交。 |

新安装向导在没有环境密钥时为本地配置文件生成一次固定值。Compose 方式要求显式配置。已有配置缺失或格式错误时，服务拒绝启动。若旧站使用过临时密钥，先核对 2FA、备份凭据和其他加密数据的恢复能力。切勿直接替换尚在使用的密钥。

保留 `-p sub2redact`，防止两个同名 deploy 目录复用项目和数据卷。把独立环境文件放在仓库外，下面使用 `/etc/sub2redact/gateway.env`。启动前核对当前 shell 没有覆盖同名配置。不要单独运行上游 standalone 文件。

```sh
docker compose -p sub2redact --env-file /etc/sub2redact/gateway.env -f deploy/docker-compose.yml -f deploy/docker-compose.sub2redact.yml config --quiet
docker compose -p sub2redact --env-file /etc/sub2redact/gateway.env -f deploy/docker-compose.yml -f deploy/docker-compose.sub2redact.yml up -d --build
curl -f http://127.0.0.1:18080/health
```

服务端默认启用 `GATEWAY_CHAT_PRIVACY_PILOT=true`。显式关闭会阻止启动。新 Key 默认使用标准规则，可在 `/privacy` 选择增强。启动后先核对实际镜像、迁移 253、254、255 和服务健康。请求读取及解压后的上限为 2 MiB，JSON 回复或 SSE 单行及待补全的事件缓冲各 8 MiB。超限可能中断回复。受限凭据返回 403，读体超限通常返回 413，未知结构返回 422，策略、推理或资源不可用返回 503。不要向生产渠道发送验收数据。

## 公开程序摘要

未挂载验单时，程序仍提供自报摘要。只有受测程序本身可与对应功能验单匹配。对同一提交重新编译通常会得到不同的程序摘要。将本次 Linux 容器**功能**验单的绝对路径写入 `SUB2REDACT_RECEIPT_FILE`，追加 `-f deploy/docker-compose.receipt.yml`。文件需能被容器用户读取，最多 128 KiB。原生程序直接配置 `GATEWAY_PRIVACY_RECEIPT_FILE`。缺失、无效、指向其他程序、缺少完整隔离检测项、使用长测记录或仅提供历史样例均无法通过。

启动时只读一次文件。核对 `GET /api/v1/privacy/build`、程序文件 SHA-256、`/privacy-proof` 及验单中的测试时间。接口禁用缓存且无需携带会话。程序自报无法证明线上配置、流量路径、站长行为或源代码未改动。启用验单前先验证隔离样本及完整发布验收记录。

## 可选中文增强

从 [AstrLink 固定版本](https://huggingface.co/QuantumNous/astrlink-guard/tree/7216b6a3b897ef903d4b1ba367ae6fb95b0fa5e4/int8) 下载 tokenizer.json、model_int8.onnx、model_int8.onnx_data 到独立目录，遵守模型 Apache 2.0 许可。设置 ASTRLINK_DIR 为该目录的绝对路径，在以上命令的 config 或 up 前再加 `-f deploy/docker-compose.astrlink.yml`。程序读取三个文件并核对内置 SHA-256，校验失败停止启动。增强目前只适合短文本，每次请求最多 64 个不同扫描字段、共 8 KiB，最多两个并发推理。超限不回退到原文。长代码请求使用默认规则版本时须告知用户中文姓名和地址可能未命中。

增强模式最多 2 路同时推理。正文不超过 1 KiB 时允许另外 2 个请求排队，单请求累计等待最多 80 ms。较大请求满载时直接拒绝。3 核小机器先按低并发短文本评估，详见[容量报告](performance.md)。

## 协议边界

POST `/chat/completions`、`/v1/chat/completions`、`/v1/messages`、`/responses`、`/v1/responses`、`/backend-api/codex/responses` 支持限定文本结构。Messages 接受固定的 `?beta=true`。三个 Responses 路径支持 WebSocket 逐轮转成 POST，每轮重新鉴权，仅接收完整历史，当前轮完成前拒绝第二个创建请求。工具定义、函数参数与结果经过检查。回复只还原普通可见文本，工具参数、签名及 ID 保持原值。客户端如果依赖真实工具参数、图片、隐式历史或未支持的协议，需要独立验证。连续文本块合并时只保留末尾缓存边界。标记按进程、用户、Key 与协议隔离，进程重启后改变。实际供应商缓存费用未经验证。

两个 Messages 计数别名与三个 Responses 的 `/input_tokens` 后缀使用与生成路径相同的文本保护。只接受已验证的参数。计数不计入生成用量。Chat 与 Responses 支持受限结构化输出，工具参数不自动恢复。代理应拒绝携带任意提示词和凭据的查询字符串。参见[完整矩阵](client-matrix.md)。

## 词表和策略

可选词表为 UTF-8 JSON，例如 `[ {"user_id":17,"words":["Project Dawn"]} ]`。文件最多 1 MiB，每人最多 128 个词，每词至少两个字符、最多 128 字节。文件含明文，限制访问且不要提交到 Git。将 `SUB2REDACT_WORDS_FILE` 设为绝对路径并追加 `-f deploy/docker-compose.words.yml`。更新后重建容器，逐账号验证。词表不能覆盖凭据阻断。

迁移 254 保存 Key 模式及版本。迁移 255 在首次启动原子记录继承结果。旧站先暂停入口，核查旧配置、模型和备份，确保所有实例配置一致，仅启动一个实例。原先开启全局增强的站点必须保留模型目录，首次启动时无显式策略的存量未删除 Key 将继承 enhanced v1。未加载模型时记录标准模式，稍后添加模型不会重新执行继承。旧配置不明时先查清再启动。已有显式版本不覆盖，新 Key 默认 standard v0。核对 privacy_policy_bootstrap、privacy_key_policy 和用户页面再恢复流量。旧版本若不支持词表、增强、故障阻断或重叠匹配修复，保持入口暂停。RC4 只用于隔离策略回退演练，含已知重叠缺陷，禁止作为线上回退目标。

## 升级与回滚

升级前停止入口并排空旧异步审核任务，保留密钥与受保护的备份。新的队列只读取按任务认证的密文，Redis 中有效期最多 30 分钟。已有数据库记录、日志、旧队列、AOF 和备份不会被自动擦除。新的重复风险指纹按站点密钥计算，并兼容查询旧 SHA-256 集合。该集合不受七天统计清理或 30 分钟队列时限约束。多实例更换密钥前须另行准备迁移和恢复方案。见[留存核查](retention-matrix.md)。

RC9 及更早版本存在已知的请求头或异常日志风险，不作为此次生产回滚候选。回退目标必须同时支持现有策略、固定密钥、审核密文和风险指纹格式。既有迁移保留，禁止删表重装。

RC8 及更早版本不要使用站内更新和回滚，原版安装程序会覆盖脱敏功能。自 RC9 起管理面板保留上游版本查询，服务端禁止从面板安装原版和切换备份。升级和回退使用已验证的独立程序或镜像，按以下步骤操作。

1. 升级前记录已验证镜像摘要、版本与配置，备份数据库和持久卷，在隔离库恢复并检验。迁移 253 新增按用户、协议、UTC 日期聚合的表，超过七日的数据按日清理。不要改动已执行迁移的内容。
2. 在独立测试实例运行下方检查。核对上游收到的内容、阻断零转发、计费次数和错误路径。用独立凭据分批放量，每批观察错误率、首字延迟、内存和模型队列。新旧实例都须执行隐私策略。
3. 发生原文外发、跨用户恢复或异常留存时暂停入口，保留不含正文的诊断数据。切回已验收的受保护镜像及对应配置，保留所有已执行迁移。若数据库版本不兼容，在独立实例恢复备份并核对新增用量。恢复前重跑合成验证。无合格版本时保持入口暂停，禁止通过关闭保护进行回滚。

## 复测

在 backend 目录运行 `go test -tags unit ./internal/privacy/... ./internal/privstats ./internal/server/routes ./internal/config ./internal/server/middleware ./internal/handler ./cmd/server -count=1`。可设置 `PRIVACY_EVAL=1`，可选指定 `ASTRLINK_TEST_DIR` 后执行 `go test ./internal/privacy -run 'TestPrivacy(Quality|Capacity)' -count=1 -v`。容量测试只计规则模式。

从 frontend 目录运行 `pnpm install --frozen-lockfile` 与 `pnpm build`，使用 pnpm 9。在 backend 目录执行 `go build -tags embed -o ../../tmp/sub2redact-rc.exe ./cmd/server`。Windows 下需要可用的 docker.cmd、本地 pgvector/pgvector:pg16 镜像和已缓存 Go 依赖。从仓库根目录执行 `python -B tools/privacy-proof/stack_smoke.py`。可选 `PRIVACY_CLAUDE=1` 及 `PRIVACY_CODEX_EXE` 指向原生 codex.exe。仅在隔离环境使用，脚本创建独立 PostgreSQL 和临时 miniredis，CLI 使用临时配置和本地拒绝代理。外网访问限制依赖客户端代理设置，未做操作系统级断网证明。

内置规则及 CPU 推理源自 Magpie v0.1.6462，保留在 `backend/internal/privacy/magpie` 的 LICENSE 与 THIRD_PARTY_NOTICES。引擎仅使用 Places 扫描规则，映射只存在于当前请求。独立 Magpie 入口仍可用作测试对照，双重替换未验收。

## 使用真实 Redis 复测

设置 `PRIVACY_WSL_DISTRO` 为已有测试 WSL 发行版，`PRIVACY_REDIS_SERVER` 为该发行版中 Redis 可执行文件的绝对路径。同目录应提供 redis-cli。脚本仅启动回环临时实例，启用追加日志并保存未压缩快照。`PRIVACY_STACK_RECEIPT` 指定完整验单输出路径，全部断言通过且资源清理完毕后才写入。未设置 Redis 路径时使用 miniredis，页面不会将它计为完整 Redis 检查。公开页面展示先前已通过的独立验单，最终构建摘要另存于 [candidate-receipt.json](candidate-receipt.json)。

## 附加试验

整栈脚本会通过临时账号登录，验证两位用户的统计与 401 响应。可设置 `PRIVACY_ROLLBACK_EXE` 指向另一份本地受保护构建，以相同临时库验证回退和返回候选版本。`PRIVACY_SOAK_SECONDS=1800` 开启 30 分钟测试，默认每秒两条并发请求，`PRIVACY_SOAK_INTERVAL` 为每轮间隔秒数。测试中混合约 1、4、32、128 KiB 文本，检查回显与阻断，最后核对用量。测试脚本只连接自行创建的回环服务。生成的验单按运行区分，未启用某项时对应字段为 false 或 null。

## RC9 扩展验收

功能测试另设 `PRIVACY_NGINX_EXE` 指向已核验官方签名的 Windows Nginx 1.28.2，脚本核对 exe 的 SHA-256 并仅在临时目录运行。使用 `nginx-fixture.conf` 的回环配置，仅开放测试路径，不能直接用于线上。保留 Claude、Codex、增强模型、RC8 回退程序、更新保护检查和真实 Redis everysec。脚本会在一次性 PostgreSQL 实例中执行备份恢复并扫描恢复后的数据。完整发布校验使用 `rc9-outage.json` 和 `rc9-duration.json`，原功能验单不含这两项扩展测试。

断连时 Nginx 错误日志可能记录完整请求 URI，即使访问日志只记录状态码。请勿把凭据、邮箱或正文放进 URL。隔离配置对两个测试路径的非空查询参数返回 400，保留不带参数的 502 错误日志。生产环境逐路由核对客户端必需参数，避免直接套用测试配置。

## Linux 原生和临时容器复验

在独立 Linux 测试机使用 Python 3.11+，预装 Docker、缓存 pgvector/pgvector:pg16，并准备同目录的 redis-server 和 redis-cli。在完整源码根目录设置 PRIVACY_REDIS_SERVER 为 redis-server 绝对路径，PRIVACY_REDIS_FSYNC=everysec，ASTRLINK_TEST_DIR 为已校验模型目录，PRIVACY_TEST_UPDATE_SHA256 为已审查程序的摘要。设置 PRIVACY_STACK_RECEIPT 为独立输出文件。运行 `python3 -B tools/privacy-proof/stack_smoke.py /absolute/path/sub2redact`。容器抽测单独设置 PRIVACY_LINUX_CONTAINER=1。原生长测取消该变量并设置 PRIVACY_SOAK_SECONDS=1800，使用另一个验单路径。测试容器使用 host 网络且仅监听回环地址，不应在生产设备运行。工具只检查指定标记，不能证明不存在其他数据留存。
