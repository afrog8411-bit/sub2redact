# Sub2Redact 候选版交付与验收

## RC17 双上游同步和 Magpie 模块接入

[同步与回归](../tools/upstream/README.md) · [策略和模型](../tools/privacy-proof/rc17.md) · [接口实测](../tools/privacy-proof/rc17-media.json) · [升级对账](../tools/privacy-proof/rc17-smoke.json)

基线 Sub2API v0.2.29 和 Magpie v0.1.6579。首次跟进 v0.1.6578 时，新增的 lookalike.go 触发人工复核。保留源码依赖，网关没有接入全局模糊还原。再跟进 v0.1.6579 仅更新版本锁，选取的 58 项内容均可按清单复现。Magpie CLI 的旧验单仍是独立历史样本。

24 项双上游测试、原版规则测试套件、94 项前端测试及类型检查通过。隔离 Docker 后端冷编译首次超时，改用临时卷并调整资源后在同步基线通过 9 个包。后续业务改动额外执行本地定向测试和 Linux 整栈预览检查。Edge 390 和 1440 像素宽度采用模拟 API 验证手动提交、显示和修改后清除。独立的真实接口测试使用合成用户及临时 PostgreSQL 和 Redis，三种试跑结果正确、无上游调用、无计费。PP-OCR 以固定权重和合成图离线验证，不默认启用。未发布到生产。

## RC16 并发图片识别复用

同一用户和密钥下的重叠请求只在图片字节、协议、模式及版本一致时共享识别。保留独立脱敏判断、回复映射和用量记录，未增加数据库迁移。新增轻量语言包只读挂载选项。见[服务器隔离对照](../tools/privacy-proof/ocr-performance.md)。

## RC15 按密钥启用图片 OCR

[使用与部署](../tools/privacy-proof/ocr-install.md) · [10 路 OCR 实测](../tools/privacy-proof/rc15-ocr.json) · [默认兼容性](../tools/privacy-proof/rc15-media.json) · [升级与回退](../tools/privacy-proof/rc15-smoke.json)

复用 Magpie v0.1.6462 的图片识别和遮挡实现，使用 Tesseract 中英文语言包，不依赖付费模型。默认关闭。单实例最多 10 个 OCR 任务，单图与所有在途图片另有像素预算。数据库迁移 257，合计 312 项。隔离测试包含开关切换、同时上传 10 张图、过载拒绝和计费对账，未启用生产流量。

## RC14 仅对正文及图片提示词脱敏

[最新处理范围](../tools/privacy-proof/media.md) · [实测对照](../tools/privacy-proof/rc14-media.json) · [切换演练](../tools/privacy-proof/rc14-smoke.json)

取消 RC13 的图片重编码、元数据清除和附件内容脱敏。附件与消息正文分别处理，文件中与正文相同的字符串不参与替换。沿用原有计费与分组逻辑，数据库没有新增迁移。RC13 的附件处理描述仅供历史对照。

## RC13 图片、附件和 Gemini

[接口与验证范围](../tools/privacy-proof/media.md) · [原版和候选版对照](../tools/privacy-proof/rc13-media.json) · [升级演练](../tools/privacy-proof/rc13-smoke.json)

新增两个独立统计分类和迁移 256。原版、RC12 及 RC13 数据库分别有 306、310、311 项迁移。首次演练每次查询单独启动数据库客户端，暂停 59.19 秒后排队超时。复用连接后按相同 45 秒排队上限复测，三次暂停 4.59、1.43 和 1.32 秒。测试机负载变化，不能据此估算线上切换时间。

## RC12 单实例升级与回退 · dev/rc12-migration

[切换手册](../tools/privacy-proof/handoff.md) · [合成数据验单](../tools/privacy-proof/rc12-handoff.json)

Linux 隔离演练从 Sub2API v0.2.29 切到 RC12，回退 RC10 后再次进入 RC12。首次核对 306 → 310 项数据库迁移及 10 项业务数据，后两次核对 12 项。三次入口暂停分别为 7.34、7.82、10.39 秒。原登录、重新登录、Key、两笔排队请求、SSE 完结、WebSocket 1012 通知、7 条用量与余额对账通过。另测活动轮次完成、取消及超时强制退出。旧工具历史的随机密钥丢失后无法验证，需要重新提供原参数。

14 项 Python 核对和故障测试通过，Go 定向测试和 Linux 并发检查通过。systemd 模板仅在临时目录替换可执行路径后做静态校验。未操作生产，未验证真实流量、历史大库扫描耗时或所有客户端的重连行为。

## RC11 缓存优化试验 · dev/rc11-cache

### 复用 Magpie 原版短标记

直接提取已内置的 Magpie v0.1.6462 的 [tag 函数](../backend/internal/privacy/magpie/internal/redact/redact.go)，只把密钥改由调用方传入。同一个合成密钥和邮箱在原版与分支上得到完全一致的 `{{EMAIL_2z3e4efj}}`。类别为 EMAIL、PHONE、PERSON、ADDRESS 和 TERM。普通模板保留。凭据仍阻断，原文映射只在请求内有效，未启用原版进程共享还原表或模糊还原。

与先前的 128 位标记相比，8 个 Base32 字符仅含 40 位摘要，碰撞风险上升，且上游可见类别。请求内冲突拒绝转发。不同请求各自维护还原表，不以标记作为授权。旧版工具历史中的长标记无法在新协议下复用，切换时应重新开始这类会话。首次切换可能导致缓存重建。

固定合成密钥、同一批消息、o200k_base 分词器。使用 `SUB2REDACT_CACHE_COST=1` 运行 `TestPrivacyCacheCost`。下表只计消息正文及多轮重发，不能直接推导费用或供应商命中率。

| 场景 | 原文 Token | 原长标记 | Magpie 短标记 | 短标记增幅 |
| --- | ---: | ---: | ---: | ---: |
| 8 轮纯编程 | 3420 | 3420 | 3420 | 0% |
| 8 轮，首轮一个邮箱 | 3492 | 3628 | 3508 | 0.46% |
| 12 轮长历史，一个邮箱 | 179166 | 179370 | 179190 | 0.01% |
| 4 轮，每轮 12 组电话和邮箱 | 2156 | 6056 | 2614 | 21.24% |

短标记版通过四组增强回归、Linux 竞态检查和网关定向测试。Codex 与 Claude Code 真实客户端连接隔离模拟上游，完成流式还原、工具回传和读写验证。三把 Key 的标记隔离，同 Key 两轮实际出站前缀相同 135,084 字节。备份恢复 41 条用量，未在抽查的日志、数据库和 Redis 中发现指定合成标记。尚未测真实供应商的缓存折扣。

### 短标记接入前的缓存基线

本地开发分支基于 main 的 adeef49。RC10 运行包与原有验单未变。新版本在启动时从既有固定站点密钥派生专用密钥。只有相同用户、Key、协议族、模式和策略版本才得到相同的替换标记。多实例须使用同一站点密钥，不同站点不能共用。稳定标记可以在作用域内关联重复值，轮换密钥会改变标记。还原表仍随请求结束而释放。

- OpenAI 缓存键只转发按作用域派生的摘要。以 `PRIVACY_CACHE_SCOPE=1` 做隔离整栈验收，模拟上游收到三把 Key 的不同摘要，同 Key 两轮共用 135,105 字节前缀。Claude 连续文本仍联合扫描，保留原缓存位置和 TTL，跨块替换可能产生空文本块，实际供应商兼容性待验。
- 增强模式对至少 1 KiB 的完整字段，仅在模型成功且无命中时记忆带密钥摘要，5 分钟有效、最多 1,024 项。每轮仍检查规则、词表及预算。任一字节改变均需重新推理。没有缓存模型命中的原文。
- 用量页按筛选条件展示缓存读取 Token 占比。供应商请求命中率变化、真实折扣和跨渠道收益均未验证。未接入真实用户或付费模型。

Linux 独立测试进程限定三个逻辑 CPU。每组预热一次，再顺序处理 104 条 4,080 字节的编程输入，核对尾部邮箱的替换和还原。共享宿主机有其他测试，数值只代表引擎样本。

| 模式 | 平均 CPU 毫秒/条 | 平均耗时毫秒/条 | 测试进程峰值 MiB |
| --- | ---: | ---: | ---: |
| 标准，历史逐条变化 | 0.166 | 0.133 | 20.14 |
| 增强，历史逐条变化 | 1931.674 | 1029.943 | 143.72 |
| 增强，历史字段完全相同，仅末轮变化 | 15.660 | 9.461 | 141.95 |

按此样本，增强冷请求每秒一条需要约 1.93 个逻辑核。加载模型前后峰值由约 19 增至 94 MiB。表中未包含网关、数据库、Redis 或外部推理，不能直接与 RC10 整栈峰值相加。用 `PRIVACY_RESOURCE_MODE=standard`、`cold`、`warm` 分别启动 `TestPrivacyResourceProbe`。后两组需设置 `ASTRLINK_TEST_DIR`。

本地 o200k_base 测量只计消息正文。纯代码 3,420 → 3,420，短历史一个邮箱 3,492 → 3,628，长历史一个邮箱 179,166 → 179,370，密集联系人 2,156 → 6,056。短历史和密集数据未达到 2% 开销目标。用 `SUB2REDACT_CACHE_COST=1` 运行 `TestPrivacyCacheCost`。标记长度优化与增强推理并发仍需改进。

已通过隐私包测试和 Linux 竞态检查、定向路由和中间件回归、前端 24 项测试、类型检查及生产构建。真实数据库和 Redis 的合成整栈测试恢复 31 条用量。未对 RC11 重新进行 RC10 的全部发布验收。

## RC10 候选源码 · 5078bf8

[受测提交](https://github.com/afrog8411-bit/sub2redact/commit/5078bf89f307a023c0d79377a8f26f2e3cbf7209) 位于 `dev/privacy-boundary-m0`。Git 远端回读已确认。发布源码、运行包和验收记录分开核对，后续文档提交不会改变受测程序的提交号。未合入主分支，未连接生产或付费模型。

[安装与验收](../tools/privacy-proof/RELEASE.md) · [交付物清单](../tools/privacy-proof/rc10-artifacts.json) · [包和源码的 SHA-256](../tools/privacy-proof/RC10-SHA256SUMS.txt)

Windows x64 ZIP 为 115.39 MiB，Linux x64 tar.gz 为 204.60 MiB。两包均包含对应平台的候选及回滚程序、两份源码、许可声明、验单和离线检查工具。分别在 Windows、Linux 全新目录中解压并运行包内检查，核对 67 和 68 个文件。另检查 Linux 程序执行权限、两份镜像内的程序和版本。交付包不含个人词表、模型权重、账号凭据或生产数据。独立验收范围、不能证明的事项和本地上游跟进机制详见下文。

| 验收项目 | 记录 |
| --- | --- |
| Windows 整栈 | [功能验单](../tools/privacy-proof/rc10-verified.json)。310 项迁移，公开程序摘要核对，缺失与格式错误的固定密钥均在启动前拒绝。真实 Codex、Claude Code 连接回环模拟上游。Nginx 七种结果，数据库恢复 48 条用量、1 条显式策略、4 行统计。 |
| 运行中切换 | [回退基线](../tools/privacy-proof/rc10-recovery.json) 为 `71c54a8`。切换与返回均检查增强 v1、用户词表、请求头保护、过时写入 409、策略库不可用 503 且上游收包为零。Windows 两个程序的 Go VCS 记录均为干净构建，源码 ZIP 注释与 CRC 通过。 |
| 真实页面 | [浏览器验单](../tools/privacy-proof/rc10-live-ui.json)。360 和 1440 像素各从密钥列表进入，检查 7 天汇总、公开页身份与摘要、切换增强并刷新，再切回标准并刷新。数据库从 v2 变为 v6，未新增生成请求。早期版本用 Edge，最终程序改用独立 Chromium Headless Shell 153.0.8010.12。 |
| Windows 首装 | [安装向导验单](../tools/privacy-proof/rc10-windows-setup.json)。在空目录中用浏览器测试数据库、Redis 和管理员表单，启动器在安装完成后切换到正式服务。首次和重启后各登录一次，确认程序、加密密钥、配置与安装锁保持一致，服务只监听回环，两次重复安装请求返回 404。 |
| Linux 容器与回滚 | [容器验单](../tools/privacy-proof/rc10-linux-container.json) 核对 31 条用量及正式镜像程序摘要。[回滚镜像](../tools/privacy-proof/rc10-linux-recovery.json) 单独完成容器验证。用镜像内两个原生程序进行[隔离回退和切回](../tools/privacy-proof/rc10-linux-rollback.json)，恢复 37 条用量。 |
| Compose 重建 | [无模型](../tools/privacy-proof/rc10-compose-standard.json) 及 [模型加词表](../tools/privacy-proof/rc10-compose.json) 两种配置，验证真实入口脚本、非 root 用户、PostgreSQL 18 命名卷、Redis 8、首次自动安装与强制重建。实测项目使用独立内部网络和临时卷，不发布宿主机端口。另有 8 种模型、词表、验单组合的静态核对。 |
| 默认规则 | [Windows](../tools/privacy-proof/rc10-standard.json) 和 [Linux](../tools/privacy-proof/rc10-linux-standard.json) 都完成未安装模型时的协议回归、失效模式校验及恢复，分别核对 29 条生成用量，无增强策略记录。 |
| Windows 30 分钟 | [首轮失败](../tools/privacy-proof/rc10-first-load.json) 有 31 次依赖探测超时。[便携版独立复测](../tools/privacy-proof/rc10-duration.json) 3,502 次转发、98 次拒绝、3,502 条用量，四项探测零错误。4 KiB 完整回环 P95 为 32.006 ms。 |
| Linux 30 分钟 | [三核长测](../tools/privacy-proof/rc10-linux-duration.json) 使用镜像内同一程序，1,800 秒、3,502 次转发、98 次拒绝、3,502 条用量，四项探测零错误。4 KiB 完整回环 P95 为 8.084 ms。网关、Redis、PostgreSQL 同时采样最高 437.67 MiB，含数据库缓存。 |
| 审核留存 | [独立存储验单](../tools/privacy-proof/rc10-audit-stores.json)。四项测试核对同步与异步摘要、密文任务、有效期、跨任务拒绝、带密钥的审核指纹及删除。仅对指定合成标记的检查结果负责。 |
| 代码回归 | Go 1.27.5，Windows 完整 unit 组 66 个测试包通过。Linux 隐私包 20 轮竞态检查通过。Vue 399 个文件、3,416 项测试通过，类型检查、生产构建和改动页面 ESLint 通过。 |
| 发布工具 | Linux 上 71 项隐私验收工具测试和 12 项发布矩阵测试通过。Windows 运行前者通过 70 项，Linux 权限检查在 Linux 实测。原版发布矩阵在 Windows 的路径与可执行位校验未通过，使用其目标 Linux 环境复测通过。Compose、运行资源和 Caddyfile 脚本检查通过。未把远端 CI 视为已通过。 |
| 数据库及限流集成 | 在 Windows 下用 Go overlay 替换三个容器启动夹具，保持原测试内容、迁移和断言。仅使用回环 PostgreSQL 18 和 Redis 8。仓储 1,754、限流 10、认证路由 137 项通过，含子测试。上游 `TestGetAccountsLoadBatch` 自带跳过，未计为通过。测试代理曾导致三个本机模拟请求失败，单独对照复现后清除强制 HTTP 代理，仓储组复跑通过。未运行需要外站的 TLS 诊断。 |

### 构建与维护

Windows 交付程序使用 `-trimpath` 和 `-tags=embed,timetzdata`。中间版本仅使用 `-trimpath` 时，离开开发环境会找不到上海时区。修复后对两份程序重新核对便携性、提交和摘要并复跑功能检查。Linux 镜像使用系统时区数据库，提取出的 Linux 程序在宿主机单独运行时也需要 tzdata。两平台均未签名。

运行包请从[安装说明](../tools/privacy-proof/RELEASE.md)开始。程序提交固定，后续校验、安装脚本、Windows 构建参数、测试证据和说明是独立交付材料。Windows 打包脚本和 GoReleaser 的构建参数均保留时区数据库，离线工具复核可执行程序内的声明。GitHub 只上传源代码、说明和不含正文的测试记录，程序、镜像和截图随本地运行包提供。

当前 Linux 镜像来自 5078bf8 的仓库多阶段 Dockerfile，运行依赖从官方 Alpine 主仓下载并交给 apk 离线验证。回滚镜像基于 71c54a8，原在线构建下载停滞后取消，仅向 Dockerfile 的两处 apk 安装添加[只读离线仓库挂载](../tools/privacy-proof/rc10-recovery.patch)，应用及前端代码未修改。两份镜像分别核验导出文件内的配置、层摘要及实际程序内容。

上游核对日为 2026-12-15。Sub2API 的 main 与 v0.2.29 解引用后同为 `b0d97176144fddc6e860a011bb43e10397650165`。Magpie v0.1.6462 对应 `4b1d81bd85e183ebbebe097a52c92f1b849547af`。每日检查会在本地候选分支上试合并新正式版，当前任务以本仓 main 为基准。在隐私分支合入前，单独与本分支对比，尤其复查鉴权顺序、受保护路由、预读、记录、计费、重试和迁移。未自动更新生产服务。

## RC10 研发记录 · 2026-12-15

开发分支 `dev/privacy-boundary-m0`。本轮仅用合成数据、回环模拟供应商和隔离库，未发布至生产。下方 RC9 与 8826597 为历史验收。

- 18d1bd7、8aa5dc9、132ca19 已加入请求头及查询参数保护、压缩体上限、计数端点、结构化输出、异常流处理、CPU 推理优化，以及从密钥列表定位单把 Key 的入口。
- b51e757、a9411d8 已缩减安全审核、限流、账户状态和上游错误留存。异步审核缓存采用按任务认证的短时密文。历史日志和旧队列仍需运营方单独处置。
- 221938e 调整低内存 Docker 构建。首次并行构建内存不足，WSL 用户服务被终止，恢复后验证三个服务均为 active。随后在限额下完成仓库多阶段镜像构建和运行验收，隔离库恢复 25 条用量。该镜像仅用于中间验证。
- 1,225 条新增合成样本首轮发现宽字符、凭据、跨文本块及地址边界问题。修复后标准和增强各重新执行，150 条凭据和 100 条分段凭据均阻断，200 条负例未改动，其他 775 条完整遮蔽并还原。此次为修复后回归，不能用作全新盲测。
- 0c0957e 保护 Gemini、Antigravity 的错误与重试，限制上游模型名写入账号冷却记录。8c4aae7 加入公开运行摘要与本地功能验单的启动校验。Edge 对 360 和 1440 像素宽度的模拟页面回归通过，前端关键组 34 文件、708 项通过，类型检查、构建通过。
- bdf304c 冻结了独立编写的 1,824 条合成样本。标准首轮电话、姓名、地址精确召回率分别为 81.25%、60.94%、41.41%。增强首轮仍有 2 个姓名完全漏过。两种模式均阻断 160/160 条凭据。7d6fe85 修复后，两种模式各 1,024 项实体精确命中并还原，640 个负例未改动，160 个凭据阻断。复测已属于回归，真实语料仍可能漏检。
- Linux 竞态检测通过，含 20 轮隔离、取消和标记冲突。Windows 三线程、Go 软内存上限 1536 MiB，4 KiB 并发 4 的标准冷请求 P95 为 1.545 ms。增强成功的 52 次 P95 为 1.210 秒，另 52 次返回 503，未证明四路容量。
- 固定密钥、审核指纹升级以及旧摘要兼容测试通过。后续整栈中的启动拒绝、受保护版本切换、正式容器及长测结果见上表。

### 尚未验证与上线限制

- 服务端和有权限的运营者仍可接触原文。开源与自报文件摘要不等同于远程证明。自动脱敏可能漏检，不能保证完全匿名、无法读取或零留存。
- 真实供应商、生产代理、外部审核和告警、崩溃转储及既有备份均未用生产流量验证。身份、计费、风险标签及部分网络元数据仍有业务用途。只对[留存矩阵](../tools/privacy-proof/retention-matrix.md)列出的合成标记及观察面负责。
- [Cursor](../tools/privacy-proof/cursor-compatibility.md) 实机、跨实例缓存收益和真实三核 4 GB 机器的峰值负载未验收。服务端只接收已适配的文本协议，图片、附件、隐式历史和未知结构会拒绝。增强并发 4 的突发测试只接纳 52/104 次。详见[性能](../tools/privacy-proof/performance.md)与[质量评测](../tools/privacy-proof/quality.md)。
- 定位为可部署到独立环境的候选版。未实施生产灰度、主分支合并、公开二进制发布或第三方背书。上线前按[部署与回退](../tools/privacy-proof/chat-pilot.md)核对配置、恢复备份、合成巡检和容量。

## 历史版本 · Linux amd64 隔离验收

源码 8826597，Go 1.27.5，CGO_ENABLED=0，embed 前端。WSL 原生程序与独立非 root 容器运行同一二进制。容器使用 scratch、只读根文件系统、临时数据区、主机回环网络、只读时区和 CA 文件。首次容器启动因缺少上海时区失败，补挂后通过。Docker Hub 连接被拒绝，尚未验收官方 Dockerfile 的 Alpine 多阶段构建。容器仅用于隔离测试。

[容器验单](../tools/privacy-proof/linux-container.json) · [原生长测](../tools/privacy-proof/linux-duration.json)。两次均核对 310 项迁移、三把 Key、双用户、工具历史、增强策略、管理更新保护、故障重试、Redis 与 PostgreSQL 恢复。长测先加载模型再切回标准模式，1800 秒内 3502 次转发、3502 条用量和 98 次拒绝。含功能测试共恢复 3522 条用量。1、4、32、128 KiB 端到端 P95 为 65.582、69.084、101.426、147.933 ms。进程峰值 RSS 180.51 MiB。四类独立探测零错误。WSL 内存约 2.84 GiB，Go 并行度 3，未证明 3 核 4 GB 整机容量。Linux 未复测桌面 CLI、Nginx 和跨版本回退。

解包后核对 SHA256SUMS.txt。运行 `python3 -B tools/privacy-proof/verify_linux.py sub2redact tools/privacy-proof/linux-container.json tools/privacy-proof/linux-duration.json`。如已安装 Go，运行 `python3 -B tools/privacy-proof/verify_source.py sub2redact sub2redact-source.zip tools/privacy-proof/linux-duration.json`。启动前在独立目录准备 PostgreSQL、Redis、时区数据库、证书及独立配置。参考 [部署说明](../tools/privacy-proof/chat-pilot.md)，禁止复用生产凭据。


本地分支 `dev/privacy-boundary-m0`。适合隔离测试，尚未生产部署。[部署、升级和回滚](../tools/privacy-proof/chat-pilot.md) · [整栈验单](../tools/privacy-proof/candidate-receipt.json) · [合成质量报告](../tools/privacy-proof/quality.md) · [HTTP 性能报告](../tools/privacy-proof/performance.md)

## RC9 反向代理与备份恢复

[扩展功能验单](../tools/privacy-proof/rc9-outage.json) 与长测对应同一受测程序。Nginx 1.28.2 初次断连测试发现错误日志记录查询字符串中的合成邮箱。隔离配置对 Chat 和断连测试路径在代理前拒绝查询参数。复测 200、403、422、404、400、400、502 共七行访问记录，仅一次到达模拟供应商。确认真实上游连接失败写入错误日志，检查日志及残留文件未检出合成标记。生产代理、日志轮转和崩溃转储仍待验证。

在临时 PostgreSQL 数据卷中以 pg_dump -Fc 备份，恢复到新库。310 项迁移、37 条用量、1 条策略和 4 行统计数量一致，用量明细与策略摘要一致。恢复后重新导出数据，未发现指定合成标记。数据库中仍有账户和认证信息，真实备份仍需加密和访问控制。

## RC9 浏览器补测

构建前端后在仓库根目录运行 `python -B tools/privacy-proof/browser_check.py`，需 Python Playwright 和 Edge。360 与 1440 像素视口均通过隐私承诺、Magpie 官方入口、空记录、长 Key 名、增强模式切换和页面宽度检查。接口由测试脚本提供合成数据，真实后端策略接口另有整栈验单。尚未验证手机实机。

## RC9 交付与验收 · 2026-12-15

受测程序源码 `5c12614`。管理面板保留上游查询，禁止原地安装、切换本地备份和下载指定版本回滚。最初的临时管理员被合规确认拦截，复测先验证 423，再在一次性数据库中准备合成管理员状态。三个管理写入接口都返回 403 和 PRIVACY_UPDATE_DISABLED，程序摘要未变。RC8 回退演练只覆盖策略与计费，RC8 缺少站内更新保护，禁止依赖它处理更新覆盖风险。

[功能验单](../tools/privacy-proof/rc9-outage.json) 覆盖 Codex、Claude Code 四轮编辑、三把 Key 前缀与用量、策略故障和重试。[30 分钟验单](../tools/privacy-proof/rc9-duration.json) 在标准模式下每秒两次请求，3502 次转发、98 次阻断、3502 条用量。网关峰值 89.49 MiB。1、4、32、128 KiB 的端到端 P95 分别为 32.519、32.162、36.711、50.056 毫秒。应用输出、PostgreSQL 导出和 Redis 快照与追加日志未发现指定合成原文标记。测试环境仅使用模拟供应商。

解压后在包根目录运行以下命令。Go 用于读取程序内嵌版本信息。源码 ZIP 对应受测提交，包外层的脚本和验单包含后续验收修订。复跑管理接口的隔离测试时，仅对已审查的 RC9 程序设置 PRIVACY_TEST_UPDATE_SHA256，值为其小写 SHA-256。不要对旧程序执行写入探测。

```sh
python -B tools/privacy-proof/verify_release.py sub2redact-rc9.exe sub2redact-rc8.exe tools/privacy-proof/rc9-outage.json tools/privacy-proof/rc9-duration.json
python -B tools/privacy-proof/verify_source.py sub2redact-rc9.exe sub2redact-source.zip tools/privacy-proof/rc9-outage.json
```

**上线限制** 仍需目标机 Docker 实际构建、3 核 4 GB 整机验证、Cursor 实机、生产代理及备份留存核查。标准模式默认开启，增强模式容量未达标。当前仍拒绝图片、附件和隐式远程续接。站长能接触原文，服务端规则存在漏检与误报。没有进行生产灰度或付费验证。

## 增强模式性能复测

4 KiB 并发 4 的成功请求 P95 为 4.174 秒，104 次中 52 次因超载返回 503，未达试点目标。双核实验 P95 为 2.255 秒，未更改默认配置。详见 [性能报告](../tools/privacy-proof/performance.md)。

## RC8 版本核对

Windows 运行包的 `-version` 显示上游 0.2.29 和 unknown。可用 Go 1.27.5 与 Python 3.11+ 执行 `python -B tools/privacy-proof/verify_source.py sub2redact-rc8.exe sub2redact-source.zip tools/privacy-proof/rc8-verified.json`。实测 Go VCS 元数据为 `2daf983e22f89951294adbe6a8b2426f1f4c56f8`，构建工作树标识为干净，匹配源码归档注释。核对范围包括程序摘要、源码 ZIP 的 CRC 和版本元数据，无法替代独立签名或可复现构建。

## RC8 交付记录 · 2026-12-15

程序源码 `2daf983`，前端显示 RC7 历史验单，站点部署状态仍标明未知。RC8 的 [功能验单](../tools/privacy-proof/rc8-verified.json) 和 [时长验单](../tools/privacy-proof/rc8-duration.json) 通过离线校验。复验命令从仓库根目录运行 `python -B tools/privacy-proof/verify_release.py sub2redact-rc8.exe sub2redact-rc7.exe tools/privacy-proof/rc8-verified.json tools/privacy-proof/rc8-duration.json`。保留两份程序原件，模型另行配置。

- 两个用户三把 Key 的标记隔离和长历史通过，出站共享前缀 135105 字节。Claude Code 读取、修改、回读临时文件，Codex 只读工具回传通过。RC8 → RC7 → RC8 保留增强策略和词表，故障零转发。未连接生产供应商。
- 标准模式 1800 秒共 3598 次，转发 3500、阻断 98、用量 3500。网关工作集峰值 91.25 MiB。1、4、32、128 KiB 端到端 p95 分别为 44.503、44.143、89.692、104.250 ms。模拟上游、网关、Redis、PostgreSQL 探测均无报错。留存仅检查指定合成标记和四类存储。
- 暂未证明 3 核 4 GB 整机容量、增强模式 4 KiB 并发 4 的延迟、Cursor 实机、真实供应商扣费或缓存、反向代理与备份留存。图片、附件和未支持协议仍拒绝。生产上线前须复核实际配置、灰度和停流条件。

## RC7 四轮编辑 · 2026-12-15

[整栈补测](../tools/privacy-proof/rc7-edit.json) 通过临时文件读取、修改和回读，保留双轮和单轮回显检查。发布校验需同时提供本次功能验单和 30 分钟验单。具体权限与边界见 [客户端矩阵](../tools/privacy-proof/client-matrix.md)。

## RC7 长历史前缀与隔离 · 2026-12-15

[前缀验单](../tools/privacy-proof/rc7-prefix.json)。相同 Key 的两次请求仅改变末轮，130041 字节历史经 JSON 转义后出站共享 135105 字节前缀。两个用户共三把 Key，同一用户的两把 Key 亦得到不同的邮箱标记。四次请求分别新增 2、1、1 条用量，回显均还原。供应商的真实缓存命中和折扣需另行测量。RC7 包内页面为构建时的历史记录，开发分支 ab6b62d 更新页面为 RC7 验单。

## RC7 发布检查 · 2026-12-15

[30 分钟验单](../tools/privacy-proof/rc7-duration.json) · [暂停与恢复](../deploy/magpie-privacy/rollback.md)

标准规则每秒一轮、双用户并发，1800 秒内 3500 次转发对应 3500 条用量，阻断 98 次。网关峰值 89.89 MiB。4 KiB 和 128 KiB 端到端 p95 分别为 40.080 和 76.994 ms。独立探测未报告错误，未复现 RC5 长测波动。期间另运行了短时路由测试。全栈功能和长测验单与 RC7、RC6 程序摘要核对通过。125 个网关路由已纳入变更检查，111 个未支持入口逐一验证 422。其余 14 个为文本、WebSocket 和只读入口，清单检查本身不证明其全功能覆盖。独立测试不能替代线上部署核验。

## RC7 请求取消及超时 · 2026-12-15

[整栈验单](../tools/privacy-proof/rc7-verified.json) · [兼容性](../tools/privacy-proof/client-matrix.md) · [容量与超载](../tools/privacy-proof/performance.md)

修复三个取消路径仍进入下游、策略查询晚于两秒却被接受的问题。隐私扫描前、字段间、模型返回后及交给下游前检查请求上下文。真实 HTTP 断连测试在首个模拟检测中取消，只进入一次检测，下游零次。运行中的单次 CPU 推理不能抢占，已发出的请求也不能撤回。查询超时后返回的策略被拒绝，测试返回 503。

定向 Go 回归及隔离整栈通过，包括真实 Claude Code Read、Codex get_goal、重试计费、存储标记检查及 RC7 → RC6 → RC7 策略演练。RC6 缺少取消及迟到策略修复，演练不代表可用于生产回退。RC7 未验证真实供应商缓存、Cursor、整机容量及生产灰度。此前长测与性能数据按版本列示。

## RC6 工具兼容性 · 2026-12-15

[客户端矩阵](../tools/privacy-proof/client-matrix.md) · [回退演练](../tools/privacy-proof/rc6-verified.json) · [分段测量](../tools/privacy-proof/rc6-stage.json)

Codex 工具调用与输出条目的 id 经字符串检查后丢弃，保持 call_id。真实 Codex get_goal 和 Claude Code Read 双轮已验证。每个客户端单轮加双轮合计三条用量。RC6 回退 RC5 再切回时，策略异常阻断和词表隔离通过。RC5 未支持本轮 Codex 兼容修复。

加载模型后切回标准模式，双用户间隔 120 ms，持续 120 秒，1938 次转发对应 1938 条用量，54 次阻断。4 KiB 和 128 KiB 的端到端 p95 分别为 34.120 和 56.111 ms。到模拟上游开始读请求体为止的 p95 分别为 33.487 和 52.997 ms，涵盖客户端、网关、数据库及本机网络。各阶段分位数不可相加。旧版 30 分钟的延迟波动未在此窗口重现，根因未确认。未证明目标机器性能。

## RC5 验收更新 · 2026-12-15

[整栈记录](../tools/privacy-proof/rc5-verified.json) · [RC4 长测](../tools/privacy-proof/rc4-everysec.json)

- 修复词表与邮箱交叠泄露、协议枚举误改。仅保留实际输出的映射，限制重叠长度、匹配开销与标记输出。生产配置拒绝关闭保护。首次升级继承请见部署文档。
- 定向 Go 单元、真实 PostgreSQL 策略集成、Linux race（privacy、privstats）、两组合成语料和 37 组 HTTP 容量测试通过。真实网关执行 310 项迁移，模拟供应商验证 Codex、Claude Code、双用户、两轮工具、重试计费、统计与合成标记留存。首次测试早于构建结束，重跑后发现 AstrLink 把 QuartzDawnFixture 片段标为凭据。保留 403 零转发断言，另用 Project Dawn 核验词表。模型误报风险仍存在。
- 同库 RC5 → RC4 → RC5 隔离演练保留增强 v1、词表、过期写入 409 和策略表不可用 503，故障转发为零。RC4 未修复交叠问题。生产须另备已通过同等保护测试的版本。
- RC5 网关中间件在 Go 并行度 3、软内存目标 1536 MiB 下，每组 40 次。4 KiB 并发 4 冷组 p95 1.034 ms，128 KiB 并发 8 冷组 37.121 ms。增强短文本 p95 397.475 ms、2.9 次/秒，每次累计分配约 102 MiB。RC4 标准模式 1800 秒内转发和用量各 3502，阻断 98，网关峰值 90.44 MiB，Redis 探测最长 662 ms。[RC5 标准模式长测](../tools/privacy-proof/rc5-everysec.json) 运行 1800.0 秒，双用户每秒一轮，转发和用量各 3459，阻断 97，网关峰值 91.0 MiB。4 KiB 和 128 KiB 端到端 p95 各为 383.962 和 575.256 ms。前端 3 个文件共 12 项测试及 Vue 类型检查通过。

## 较早版本实现与证据

| 阶段 | 交付 | 验证范围 |
| --- | --- | --- |
| M0 | Magpie 规则和独立请求映射 | 100 个并发独立会话。相同进程、用户、Key 和协议内的标记稳定，还原只读当前请求的映射。重启后标记改变 |
| M1 | 默认开启 Chat 文本脱敏、敏感凭据拦截及错误记录保护 | 临时库完整执行 307 项迁移，两个合成用户首批 10 次请求中 9 次转发、1 次拒绝，9 条用量记录共 153 输入和 45 输出 token。另一次 503 重试两次出站正文一致，用量记录 1 条 |
| M2 | 原生 Responses、Messages、工具参数检查、SSE 和 WebSocket | Codex CLI 0.172.0 与 Claude Code 2.1.280 分别通过本机真实网关和模拟模型的单轮流式回显。三个 WebSocket 入口在独立适配器测试中各验证两轮完整历史和分片。工具参数、签名、ID 不还原 |
| M3 | 补充中文姓名、街道地址、保留域邮箱及分段手机号识别，可选 AstrLink CPU | 增强模式两组各 1,400 条合成回归样本通过。第二组曾失败，参与调试后不能作为独立准确率证明。规则模式 4 KiB 并发 4 冷组 p95 1.043 ms，128 KiB 并发 8 冷组 40.519 ms、热组 6.059 ms |
| M4 | 本人七天统计 `/privacy`、公开验单 `/privacy-proof`、站长承诺和 Magpie 下载 | 独立 PostgreSQL 验证聚合、清理与跨用户隔离。8 项前端测试、类型检查、Vite 构建和后端嵌入式构建通过。验单页面嵌入上一轮被测程序摘要，当前交付文件的摘要见独立验单 |

### 验证环境

Windows amd64、Go 1.27.5、PostgreSQL 16、WSL 临时 Redis 8.0.4。使用随机回环端口、独立数据库与临时 CLI 目录。退出时释放临时服务。检查应用标准输出及错误、PostgreSQL 数据导出、Redis 未压缩 RDB 和增量 AOF，没有检出三组指定合成标记。只匹配指定明文标记。生产反向代理、监控、备份、崩溃转储和所有编码形式仍未覆盖。没有使用生产用户数据或付费模型。

后端按 `unit` 标签复测配置、处理器、隐私、网关中间件、路由、统计和启动程序七个包。CI 增加独立的竞态检测和源码构建部署配置检查。本地 WSL 使用 Linux amd64、Go 1.27.5 和 GCC 执行 `go test -race -mod=readonly -count=1 ./internal/privacy ./internal/privstats`，两包均通过。未对所有网关包运行竞态检测。

## 上线前必须继续确认

1. 默认保护仅开放已支持文本路径及指定只读路径。图片、附件、未验证字段与其他生成端点会被拒绝。WebSocket 需要完整历史，暂不支持依赖远程历史 ID 的续接。已验证工具结构，尚未完成多工具真实项目编辑和 Cursor 实机测试。
2. 服务端接触原文，站长承诺不人工查看。未识别内容、部分自定义头和剩余上下文可能外发。统计采用有界异步队列，满载或数据库故障时可能漏计。用量日志的条数和 token 已验证，实际供应商扣款与缓存命中率尚无证据。
3. 中文增强限制为每请求 8 KiB 不同扫描文本、64 个不同字段和两路推理。超限拒绝。长上下文默认走规则。HTTP 测试限制 Go 并行度与软内存目标，未证明 3 核 4 GB 整机持续吞吐。30 分钟长测前两次出现等待响应头超时，保留故障记录。同库程序回退与重新升级演练已通过。仍需目标机容量与实际灰度验收。
4. 线上验收前按独立 Compose 配置构建。使用本地模拟供应商复测，再对照镜像摘要、配置、运行指标和监控留存。不要把原版镜像或关闭保护作为回滚目标。

## 补充验收

- [用户隔离](../tools/privacy-proof/release-panel.json) 两位临时用户分别登录后调用本人汇总接口，检查次数为 6 和 4，脱敏数为 5 和 4，拦截数为 1 和 0。未登录请求返回 401。HTTP 响应禁用缓存。
- [回滚演练](../tools/privacy-proof/release-rollback.json) 在临时数据库保留迁移 253，切换到前一版保护程序再切回候选程序。两次验证普通回显与拦截，数据库迁移集合保持一致，用量增加两条。未接入生产。
- [快速对照](../tools/privacy-proof/release-fast.json) 45.07 秒内两个并发用户处理 1,086 个请求，1,056 次转发对应 1,056 条用量，30 次被拦截。峰值工作集 87.80 MiB。仅网关进程计入内存。
- 早期两轮长测在约第 5 分钟超时。第二轮第 498、499 号请求等待响应头超过 10 秒，两次上游请求及用量均已出现，健康检查仍正常。快速对照跨过相同请求数，尚不能确定根因。另一次启动时首条请求返回 503。测试工具随后改为先写入临时账号，再启动待测程序，PostgreSQL 使用临时内存卷。保留 10 秒超时。
