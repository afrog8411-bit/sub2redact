# 从 Sub2API 切换到 Sub2Redact

适用范围是 Linux 单机、systemd 直接启动的单个网关，原版 v0.2.29 或迁移记录完全兼容的受保护版本。**需要维护窗口**。外部域名、请求路径、Key 和数据库不变。入口在内存中限制等待请求数，旧服务退出后才启动新服务。请先读[后台任务和计费检查](migration-jobs.md)。Compose 覆盖文件只设置退出宽限时间，不能直接套用本脚本。

RC13 新增第 311 项迁移以记录图片与 Gemini 统计，可从 306 项原版或 310 项保护版迁入。核对脚本复用数据库连接，每批独立只读。回退旧保护版可能再次拒绝图片及 Gemini 请求。见 [RC13 切换验单](rc13-smoke.json)。RC14 沿用 311 项迁移，图片和附件改为原样转发，见 [RC14 切换验单](rc14-smoke.json)。

RC15 增加第 312 项迁移，为每把 Key 保存独立的图片保护开关，旧 Key 默认关闭。使用最新版切换脚本，若已有 Key 开启图片 OCR，目标构建必须报告图片 OCR 可用，否则不恢复流量。请勿使用旧脚本回退。[RC15 隔离验单](rc15-smoke.json)

## 事先准备

1. 用备用环境和合成数据演练。备份并验证 PostgreSQL、Redis、配置、词表、模型和旧程序可恢复。保留原 JWT 密钥、TOTP 加密密钥（64 位十六进制）、数据库、Redis 库号和站点地址。不要覆盖已有加密密钥。未设置过 TOTP 密钥的站点先核对是否已有加密数据。原版初次迁移若不需要全员增强，先不加载模型，确认旧 Key 策略后再开放增强选项。增强模式有长度限制。
2. 在可信的固定版本源码中构建前端并嵌入服务端，见[部署说明](chat-pilot.md)。在 backend 目录编译入口 `go build -o /opt/sub2redact/sub2handoff ./cmd/sub2handoff`。单独安装已核验的新旧应用到只读的不同文件。让 `/opt/sub2redact/current` 软链接指向正在使用的旧文件。只有管理员能更改该目录，不要在线替换文件或同时启用自动更新。
3. 参考 [systemd 模板](../../deploy/handoff/) 配置独立的同名低权限用户、原工作目录、资源文件和私有环境文件。调整现有服务，禁止重复启动。示例应用只监听 127.0.0.1 的 18080 端口，入口只监听 18081。必须在应用配置或环境中设置对应的 host 和 port。先验证旧服务能按此布局正常启动。首次接入入口本身也应安排维护窗口。
4. 可信反向代理固定转到 18081，保留 Host 和 WebSocket 升级，覆盖外部传入的转发头，禁用响应缓冲、请求体落盘、正文日志和上游重试。限制请求大小及连接数，读取超时应覆盖排队和推理。禁止绕过入口直连应用。入口重启默认暂停，控制套接字只供管理员和入口进程使用。
5. 安装 Python 3.11+、psql。以管理员运行，显式设置 PGHOST、PGPORT、PGUSER、PGDATABASE、PGPASSFILE（权限 0600），审计账号须能只读查看全部行。人工确认和应用连到同一主库、相同 schema，无 RLS 过滤。脚本无法自动判断两个配置是否指向同一库。冻结其他写入和定时任务。用副本测量全表核对耗时，特别是 usage_logs。每批 4096 行，在停写期间比较，后台写入可能导致拒绝切换。

## 切换

首次接入时，在确认目标确为现有服务、未处于迁移失败状态后，放行原有流量。此时原版仍然没有新增保护。不要在未完成迁移时对外宣称已经脱敏。

```sh
ctl=/run/sub2handoff/control.sock
curl -fsS --unix-socket "$ctl" http://localhost/status
curl -fsS --unix-socket "$ctl" -X POST http://localhost/resume
```

以下命令在仓库根目录运行。SHA256 应取自经过独立核验的发行清单。首次从原版升级才使用 --from-upstream。

```sh
python3 tools/privacy-proof/handoff.py --unit sub2redact.service \
  --control "$ctl" --current /opt/sub2redact/current \
  --target /opt/sub2redact/releases/rc12 --sha256 "${SHA256:?}" --from-upstream
```

后续升级或回退用同一命令，去掉 --from-upstream，改用经过验证且兼容当前策略、词表和数据库的受保护目标与摘要。**只有正在退出的程序支持 RC12 排空时**才可加 --drain-websockets。否则等待所有 WS 自行断开。HTTP 排空默认 180 秒，达到期限且原进程未变则恢复原流量并取消升级。应用收到 SIGTERM 后另有 180 秒处理活动轮次，调整时一并提高 TimeoutStopSec 或容器退出宽限时间。

入口示例最多排队 64 条、每条最多 45 秒，满队或超时返回 503。旧 SSE 可继续完成。RC12 的 WebSocket 当前轮次完成后以 1012 关闭，客户端需重连并发送完整历史，切勿盲目重放已计费请求。旧工具标记无法验证时会返回 422 和 privacy_legacy_tool_history，需客户端从可信本地历史恢复原工具参数或新开会话。未支持的输入类型仍会被拒绝。

## 失败处理和验收

- 程序核对迁移记录、业务摘要、进程文件、健康和运行摘要后自动恢复入口。首次迁移启动失败保持暂停，禁止切回明文原版。后续候选失败只在旧保护版通过复核时自动恢复。核对失败、异常退出或脚本中断先查 status、systemd 状态、软链接及账务。禁止直接 resume 或覆盖数据库。若首次升级已经写入新结构，需在停流状态修复并人工按备份核对，不能再次按原版基线运行。
- 摘要覆盖用户、Key、组、账号、关联、倍率、套餐、订阅和用量等十项，后续额外核对 Key 策略与图片账号设置。排除更新时间及部分活动时间。不会自动检查外部模型、词表、所有任务或未结算账务。运行摘要为自报值。上线后按[核账步骤](migration-jobs.md)对账，再恢复定时任务。
- [隔离验单](rc12-handoff.json)使用原版提交 b0d97176144fddc6e860a011bb43e10397650165、RC12、RC10、RC12，Linux 本地进程、PostgreSQL 16、Redis 8 和回环模拟上游。没有连接生产、真实付费模型或 systemd 服务。复测时提供临时 Docker 环境、pgvector/pgvector:pg16 本地镜像、PRIVACY_REDIS_SERVER 指向测试 Redis 程序、Python websockets 16，并执行 `python3 -B tools/privacy-proof/migration_smoke.py 原版程序 RC12程序 RC10程序 入口程序`。只用可信测试程序。该小数据样本不能预测大库停顿时长。
