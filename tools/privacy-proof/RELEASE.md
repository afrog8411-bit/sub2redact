# Sub2Redact RC10 安装与验收

程序源码 [5078bf8](https://github.com/afrog8411-bit/sub2redact/commit/5078bf89f307a023c0d79377a8f26f2e3cbf7209)，回滚基线 [71c54a8](https://github.com/afrog8411-bit/sub2redact/commit/71c54a8c5875fddd3435438a669d61de05ea923c)。本页用于单独交付的运行包。执行命令前先解压，切换到含 `SHA256SUMS.txt` 的目录。仓库中的验收工具、报告和部署说明会在受测程序之后继续更新。

**先在独立环境验证。** 该候选版未在你的生产环境部署，未接入真实用户数据，未使用付费推理。不要把原 Sub2API 的数据目录、数据库、Redis、密钥或流量接到新站点。真实上线另行安排。

## 1. 核对收到的文件

- `sources/` 内有两份源码归档及对应提交。安装包根目录是当前版，`rollback/` 是隔离回退演练通过的版本。Linux 包另含两个 `docker save` 镜像，Windows 包提供原生服务端。
- 安装前在全新解压目录执行 `python3 -B tools/privacy-proof/verify_package.py`。需要 Python 3.11 以上。Windows 可用 `py -3 -B tools/privacy-proof/verify_package.py`，还需能通过 PATH 调用 Go 1.27.5 读取构建元数据。Linux 检查不会启动 Docker、导入镜像或访问网络。
- 用另一条可信渠道核对压缩包摘要。校验脚本只验证文件、程序、源码归档与验单之间的一致性。发行包没有独立签名。不要把站长自报的匹配结论当作远程证明。
- 模型权重和私人词表不随包提供。标准模式不依赖模型。第三方声明见 `LICENSE`、`LICENSES/`、`notices/`。组件清单基于两平台程序的 Go 模块信息及安装的前端依赖，浏览器最终打包内容可能更少。

## 2. Linux 新站点

需要 x86-64 Linux、Docker 和 Compose 2.24.4 以上版本。确认本机没有使用同名项目、容器、卷和端口的服务。运行包没有捆绑 PostgreSQL 与 Redis 镜像，先准备 `postgres:18-alpine`、`redis:8-alpine`。离线主机可以在其他可信设备上获取，再按镜像摘要核对和导入。

以下示例从当前包加载网关镜像。请自行选择新的、位于安装包外的私有目录。将示例邮箱换成新站管理员的邮箱。初始化命令只生成新站配置，不会覆盖已有文件。

```sh
docker load -i image.tar
install -d -m 0700 /etc/sub2redact
python3 -B tools/privacy-proof/init_env.py /etc/sub2redact/gateway.env \
  --admin admin@example.invalid --receipt tools/privacy-proof/rc10-linux-container.json
```

在可信终端通过私有文件取得初始登录密码并备份该文件。不要将其发到聊天、工单、版本库或共享日志。首次安装不需要将管理员密码交给工具或模型。确认当前 shell 中没有覆盖同名变量的旧配置。

```sh
docker compose -p sub2redact --env-file /etc/sub2redact/gateway.env \
  -f deploy/docker-compose.yml -f deploy/docker-compose.sub2redact.yml \
  -f deploy/docker-compose.receipt.yml config --quiet
docker compose -p sub2redact --env-file /etc/sub2redact/gateway.env \
  -f deploy/docker-compose.yml -f deploy/docker-compose.sub2redact.yml \
  -f deploy/docker-compose.receipt.yml up -d --no-build --pull never
curl -fsS http://127.0.0.1:18080/health
curl -fsS http://127.0.0.1:18080/api/v1/privacy/build
```

核对 `receipt_match` 为真、程序摘要与 `rc10-linux-container.json` 一致。未匹配时先查是否挂载了另一版本的验单或自行重编译了程序。登陆后检查 `/privacy-proof`、`/keys` 和 `/privacy`。此时只开放本机回环端口 18080，反向代理、域名和公网访问不在上述步骤内。

如需中文增强，先按照 [模型说明](chat-pilot.md) 准备固定版本的三个文件，在环境文件设置 `ASTRLINK_DIR` 的绝对路径，并在两条 Compose 命令的子命令前追加 `-f deploy/docker-compose.astrlink.yml`。用户词表另设 `SUB2REDACT_WORDS_FILE` 并追加 `-f deploy/docker-compose.words.yml`。所有实例使用一致的模型、词表和固定加密密钥。不要在真实用户数据上尝试未验证的词表。

## 3. Windows 新站点

原生程序需要独立的 PostgreSQL 和 Redis。下列 PowerShell 7 命令从包根目录启动本机服务。请先确认 18080 未占用，默认数据目录 `%LOCALAPPDATA%\Sub2Redact-RC10-Data` 专用于此站点。已有站点不要重复安装。

```powershell
pwsh.exe -NoProfile -File .\start-sub2redact.ps1
```

在浏览器访问 `http://127.0.0.1:18080/setup`。使用独立数据库、Redis 和新的管理员密码。向导写完配置与安装锁后，启动器只结束自己创建的安装进程，随后以同一数据目录运行服务。访问 `/health`、`/login` 与 `/privacy-proof` 确认状态。终端保持打开，Ctrl+C 停止。再次运行相同命令时直接进入已安装的服务。

可用 `-DataDir` 指定包以外的独立私有路径，`-Port` 调整端口，`-ModelDir` 和 `-WordsFile` 读取经核验的模型和词表。启动器专用于由该流程创建的本地站点，始终限制在 IPv4 回环地址，不沿用其他站点的数据库或认证环境变量。首次安装把持久密钥写入本地配置。限制 Windows 目录 ACL，备份配置、安装锁和密钥，后续启动沿用相同选项。只运行裸程序时 Windows 向导不会自行切换进程，且缺少这些环境约束。

## 4. 验收与回退

1. 检查会话、计费、日志权限和反向代理。只允许合成用户连接模拟上游。站内更新不能用于安装原版 Sub2API。
2. 用两把不同 Key 发送同一个虚构邮箱。检查上游只看到不同的替换标记，本轮回复可还原，其他 Key 的标记不能还原。再提交合成凭据并确认上游没有收到请求，也没有新增用量。
3. 启用增强时先验证短中文文本及超限拒绝。确认用户能在密钥列表进入对应设置，刷新后仍保留选择。检查 7 天统计和授权隔离。下载 Magpie 仅供用户自愿在设备上先做脱敏。
4. 升级前保存数据库、卷、固定密钥、模型、词表和镜像标识，暂停入口并排空旧审核队列。若原站曾使用全局增强，首次升级启动前必须保留模型目录，详见 [旧 Key 继承规则](chat-pilot.md)。
5. 发现明文外发、跨用户还原或敏感日志时停流，先核实影响和是否需要轮换凭据。回退基线缺少后来增强的部分姓名识别和 UI 改动。若事故涉及回退版本也存在的问题，保持入口暂停并向前修复。
6. Linux 回退使用 `docker load -i rollback/image.tar`。在原私有环境文件中只更改 `SUB2REDACT_VERSION` 为 `rollback-71c54a8c5875fddd3435438a669d61de05ea923c`，并把 `SUB2REDACT_RECEIPT_FILE` 指到包里的 `tools/privacy-proof/rc10-linux-recovery.json` 绝对路径。沿用相同 Compose 项目、数据卷和保护配置执行上方启动命令。切回候选版时恢复原镜像标签和验单路径。
7. Windows 回退先停止程序，在原启动命令后加 `-Rollback`。启动器会同时切换到 `rollback/sub2redact.exe` 和 `tools/privacy-proof/rc10-recovery.json`。保持数据目录、模型和词表不变。先在隔离恢复库验证两种模式和计费，再决定是否恢复实际流量。

不要删除持久卷、回删迁移、复用其他站点的安装锁或关闭保护。无法确认兼容时保留停流状态。完整证据和局限见 [开发记录](../../docs/DEVELOPMENT_PROGRESS.md)、[客户端范围](client-matrix.md)、[留存矩阵](retention-matrix.md)、[质量](quality.md)及[性能](performance.md)。
