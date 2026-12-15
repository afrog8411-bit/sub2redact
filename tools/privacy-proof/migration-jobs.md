# 迁移时的后台任务与计费

**生产环境只允许一个应用进程连接生产数据并运行。先停旧，再启新，预留维护窗口。** 禁止同库双写、滚动替换、双实例按比例分流，也不要让新实例零流量接入生产库或生产 Redis 预热。回滚同样遵守此顺序。

## 为什么切流不足以隔离

以下路径相对 backend/，结论来自静态审查，未做双实例实测。

| 环节 | 代码依据与影响 |
| --- | --- |
| 启动 | cmd/server/main.go 先初始化应用再监听 HTTP。internal/service/wire.go 在构造服务时启动多个定时器，入口未分流也会运行。 |
| Redis 并发计数 | internal/service/wire.go 的 ProvideConcurrencyService 启动时调用 CleanupStaleProcessSlots。internal/service/concurrency_service.go 按进程生成请求前缀。internal/repository/concurrency_cache.go 的 startupCleanupSlotScript 删除前缀不同的槽，清理流程也删除等待键。旧进程仍在服务时，账号和用户并发数可能被低估。分开 Redis 又会分开计数和基于 Redis 的锁，无法解决共享数据库的竞争。 |
| 定时账号测试 | internal/repository/scheduled_test_repo.go 的 ListDue 普通查询到期计划。internal/service/scheduled_test_runner_service.go 每分钟扫描，先调用上游，再保存结果和更新计划。两进程可能同时执行同一计划，产生额外费用或重复调整账号状态。 |
| 渠道监控 | internal/service/channel_monitor_runner.go 的 inFlight 仅在本进程内防重。启用主动探测时，两进程可能各自调用 RunCheck。定时备份、支付订单过期扫描有各自的选主锁，保护范围仅限对应任务。 |
| 异步计费 | internal/service/usage_record_worker_pool.go 的队列驻留本进程，Stop 等待执行完毕。usage_billing_lane.go 按用户在进程内合批，停止后新命令直接调用仓储。internal/repository/usage_billing_repo.go 按 request_id 与 api_key_id 去重并核对指纹。强杀可能丢失尚未落库的任务，换请求 ID 重放也可能再次扣费。 |

## 切换与放行

1. 演练使用独立 PostgreSQL 副本、独立 Redis、独立数据目录和测试凭据。启动前在网络层阻断真实上游、支付、通知、备份写入等外呼，防止复制来的计划自动执行。禁止镜像真实计费请求。
2. 记录旧版本、配置和任务启用状态。暂停可控的自动探测与定时测试，避开备份、恢复及长任务。关闭旧实例自动拉起机制，入口进入维护，停止新请求、自动重试和直接访问。等流式响应、长连接、在途上游调用结束。记录切换窗口请求标识、用量与余额基线，避免记录密钥或提示词。
3. 向旧进程发送 SIGTERM，给容器足够退出时间。原版的 HTTP 关闭限时 5 秒，RC12 默认给 HTTP 和 WebSocket 共 180 秒，Server exited 在延迟清理前打印。cmd/server/wire.go 并行停止工作池和计费通道，再关闭基础连接，10 秒超时告警在清理后检查。不要按固定秒数强杀。检查日志中 UsageRecordWorkerPool、UsageBillingLaneCombiner 的清理成功信息及其他失败、超时、队列丢弃和结算错误，确认进程已退出且不会重启。
4. 保持入口关闭。按请求标识和 API Key ID 核对切换窗口内应计费请求的 usage_logs、usage_billing_dedup（含归档）与余额或订阅额度变化，结合上游回执排查差异。超时、强杀、记录缺失或扣费不明时暂停放行，逐笔核实，禁止整批重放。保存停写后的可恢复备份和配置，保留 Redis 状态，勿清库。
5. 确认旧进程已退出后，仅启动一个新实例。检查迁移、数据库与 Redis 连接、任务状态和健康检查。使用获准的测试请求核验一次结算，确认无重复探测及异常后恢复流量和原任务设置。若未授权真实调用，用隔离演练验证结算并注明生产未实测。

## 回滚

重新封入口、排空、停止新进程并核账。确认旧版能读取当前表结构及新增数据后再单独启动旧版。若不兼容，保持维护，先核对切换后的新增账务与任务，再制定兼容修复或增量恢复方案。禁止直接覆盖已产生新交易的生产库。
