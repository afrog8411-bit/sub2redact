# 编程客户端兼容性记录

2026-12-15，[RC7 复测](rc7-verified.json) 通过下述双客户端流程。HTTP 扫描中途断连单独以回环测试验证。RC7 回退 RC6 的演练仅核对策略与用量，RC6 仍存在迟到策略与取消处理问题。

2026-12-15，Windows，RC6 内嵌前端。使用临时目录、临时账号、回环网关、模拟上游、真实 PostgreSQL 和 Redis。见 [协议及回退验单](rc6-verified.json) 和 [分段延迟复测](rc6-stage.json)。

| 客户端及协议 | 运行方式 | 已验证结果 | 限制 |
| --- | --- | --- | --- |
| Codex CLI 0.172.0，Responses SSE | 只读沙盒、独立 CODEX_HOME、禁用联网搜索，单轮使用 ephemeral，双轮需要临时会话存储 | 单轮邮箱回显。第二次任务执行 get_goal，空目标结果送回上游，完整历史内标记稳定，丢弃两种条目的 id，保留 call_id，最终恢复邮箱。共 3 条用量 | 未验证补丁执行、远端历史或真实供应商缓存 |
| Claude Code 2.1.280，Messages SSE | bare、独立配置、无会话持久化、仅允许 Read | 单轮邮箱回显。双轮 Read 读取临时文件，工具结果中的合成邮箱出站脱敏，最终还原。共 3 条用量 | 未开放写入或执行命令，未覆盖多工具并行 |
| Python HTTP，Chat Completions | 合成工具及双用户 | 两轮工具历史验证和跨 Key 拒绝，重试一次登记一条用量 | 未接入真实付费供应商 |
| Cursor | 当前环境未找到客户端 | 待实机验证 | 不以其他客户端结果替代 |

按 [部署验收](chat-pilot.md) 运行 stack_smoke.py。设置 PRIVACY_CLAUDE=1 和 PRIVACY_CODEX_EXE 为原生 codex.exe 绝对路径，同时启用各自的单轮及工具测试。使用临时配置和代理，未提供操作系统级网络隔离。需要检查验单中的 claude_read、codex_goal 以及相应 SSE 字段。测试期间不要使用生产账号或真实内容。

RC5 在 Codex 第二轮无法处理工具条目 id。RC6 回退到 RC5 的演练仅验证保护策略、词表、故障阻断、计费和重启，回退后 Codex 双轮兼容性会下降。实际切换流量前须评估该影响。
