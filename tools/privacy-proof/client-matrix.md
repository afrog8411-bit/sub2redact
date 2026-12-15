# 编程客户端兼容性记录

## 5078bf8 的实测范围

[Windows 功能验单](rc10-verified.json) 核验真实 Codex 和 Claude Code 的回环交互，外部推理均由模拟上游替代。三条 WebSocket 路径共 6 次成功、6 次拒绝。Responses 输入计数有 3 次本地估算、6 次拒绝。Messages 计数有 2 次模拟上游请求及 4 次拒绝，没有生成用量。两次 Chat 工具轮次合计记 2 行用量。以下 RC10 中间记录的协议范围仍适用。

没有桌面 CLI 时可设置 `PRIVACY_PROTOCOL_FIXTURES=1`，脚本会单独创建两种平台的合成凭据，走相同的 WebSocket 和计数探测，验单中 CLI 状态仍为 false。需要 Python 3.11 以上及支持同步客户端和 `proxy=None` 的 websockets 包。本次使用 16.1.1。

## RC10 中间验单，2026-12-15

**Codex CLI 和 Claude Code 已在 Windows 隔离环境跑通下列流程。Cursor 实机待验。** 两个命令行客户端连接本地网关，模拟上游按脚本返回文本和工具指令。数据库和 Redis 使用真实服务。下表中的用量指测试库新增记录，未核验付费供应商账单。

验单为仓库上一级目录的 `tmp/rc10-errors-stack.json`，生成于 04:46:58 UTC，网关可执行文件 SHA-256 为 `f6b157cb4f1229fc881427d4a757e48947ab3f4fb20862f2dc8fe6dd95e247d6`。这是一次本地运行的记录，未随本文收录。本文对照该验单与当前脚本，未另跑客户端。验单中 `container_image` 和 `soak` 均为空，结果仅适用于该次构建与样例。

### 客户端实际执行了什么

| 客户端 | 接口与本地操作 | 本次证据 | 限制 |
| --- | --- | --- | --- |
| [Codex CLI 0.172.0](codex_probe.py) | `/v1/responses` 流式回复。单轮回显，另一次用两轮执行只读 `get_goal` 并回传空目标 | `codex_sse`、`codex_goal` 均通过。完整历史中的标记保持一致，工具条目的 `id` 移除，`call_id` 保留，终端恢复邮箱。共 3 条用量 | 只读沙盒。未验证写补丁、命令执行、远端历史或 Codex 自身的 WebSocket 连接 |
| [Claude Code](claude_probe.py) | `/v1/messages` 流式回复。单轮回显、两轮 Read、四轮 Read → Edit → Read → 回显 | `claude_sse`、`claude_read`、`claude_edit` 均通过。临时文件标签更新，合成邮箱保留，出站工具结果已替换，终端恢复邮箱。共 7 条用量 | 只操作指定的临时文件，编辑仅替换普通标签。未测任意项目、并行写入或命令执行。验单未存 Claude 的版本号 |
| [Cursor 编辑器](cursor-compatibility.md) | 未找到可用客户端。自带 Key 的自定义地址经厂商后端访问 | 未取得真实请求或界面结果。下表中的 Chat 样例只验证网关 | 本机回环无法覆盖这条链路。不能据此保证原文离开编辑器前已被替换，也未验证 Agent、Tab 补全或索引 |

### 可在本地独立核验的协议

[整栈脚本](stack_smoke.py)以 Python 客户端发送合成数据。[编程协议脚本](stack_programming.py)检查真实网关和模拟上游之间的报文。它不会启动 Cursor 或实际执行下表中的 `lookup` 函数。

| 协议与入口 | 观测结果 | 证据边界 |
| --- | --- | --- |
| Chat SSE，`/chat/completions`、`/v1/chat/completions` | `programming` 中第一轮收到两个交错分片的 `lookup` 调用，第二轮带两个合成结果，文本跨分片还原。两轮共 2 条用量，输入 34、输出 10 个 token。两个入口合计拒绝 8 个错配请求，均为 422 且未出站 | 每个路径各承担一轮。工具参数中的标记不还原，受保护的真实路径或邮箱可能无法直接交给工具使用 |
| Chat 结构化输出和流中错误 | `output_check` 中受限 `json_schema` 成功，含引号、反斜杠和换行的词条在 JSON 字符串值内还原。敏感枚举返回 403，零出站。另一次流已发出部分文本和用量，随后返回通用 `upstream_error`，未重试。两次出站合计 2 条用量 | 整栈只验了 Chat 的一个结构化成功样例。[单元用例](../../backend/internal/privacy/structured_reply_test.go)另覆盖 Chat 和 Responses 的 JSON、流式 JSON 及保留字段名 |
| Responses WebSocket，`/v1/responses`、`/responses`、`/backend-api/codex/responses` | `responses_ws` 中每个连接完成两轮完整历史请求，共 6 次成功、6 条用量，增量文本和最终快照均还原。另有 6 次拒绝，分别为隐式历史 422、受限凭据 403 | Python 连接网关，网关逐轮转成 HTTP POST。未验证上游原生 WebSocket 或同一连接上的并行生成 |
| Responses 预估输入量，上述三个路径分别追加 `/input_tokens` | `responses_ws.local_counts` 为 3，`denied_counts` 为 6。正常请求返回正整数，全部预检零出站，未新增用量 | 本次自定义供应商走本地估算，未核对真实模型分词精度 |
| Messages 预估输入量，`/v1/messages/count_tokens`、`/messages/count_tokens?beta=true` | `count_tokens` 中两次压缩请求脱敏后转发，元数据移除，模拟上游各返回 73。另有 4 次拒绝，受限凭据 403、带 `stream` 字段 422。用量增量为 0 | 这两次预检由 Python 发起。73 是固定测试值 |
| Chat 多轮、重试与请求头 | `tool_replay` 核对跨 Key 拒绝和同 Key 回放。`retry`、`rate_limit_retry` 分别模拟首次 503、429，压缩请求各尝试两次、各记一条用量。`metadata_checked` 核对 4 种含敏感值的请求头返回 403、零出站 | 只覆盖指定请求头和失败顺序。流中已返回部分文本的错误另见上文 |

同一 Key 两次提交 130,041 字节的合成历史，模拟上游收到的请求共有 135,105 字节相同前缀。跨用户及同用户不同 Key 共得到 3 种标记。该结果仅证明此次报文的前缀稳定性，供应商缓存命中和费用仍待实测。

### 怎样复验

按[部署验收](chat-pilot.md)准备隔离构建，将 `PRIVACY_STACK_RECEIPT` 设为新的验单路径，选好下方开关后从仓库根目录运行 `python -B tools/privacy-proof/stack_smoke.py`。脚本默认运行 Chat 用例。

- `PRIVACY_CODEX_EXE` 指向原生 `codex.exe`，脚本要求 0.172.0。该开关也启用 Python WebSocket 和 Responses 计数测试，依赖支持同步客户端及 `proxy=None` 的 `websockets` 包。
- `PRIVACY_CLAUDE=1` 需要 PATH 中可用的原生 `claude.exe`。该开关也启用 Python Messages 计数测试。编辑流程仅在临时测试进程启用 `acceptEdits`。
- 真实 Redis 需另配 `PRIVACY_REDIS_SERVER`。客户端使用临时配置和本地拒绝代理，未提供操作系统级断网证明。请只用合成数据和临时账号。未开启项目的 `false` 或 `null` 不能记为通过。

## 历史记录，RC7 及更早版本

[RC7 四轮编辑验单](rc7-edit.json) 增加了 Claude Code 的 Read → Edit → Read → 最终回显。前两次配置因工具权限失败，隔离测试改用临时工作目录内的绝对路径，显式列出 Read、Edit 并仅在该测试进程设置 acceptEdits。模拟上游固定指定临时 contact.txt，只替换普通标签。验证本地邮箱未改、四次出站未出现邮箱、回读新标签、客户端最终还原、七次 Claude 调用对应七条用量。该参数允许工作目录内编辑，仅在受控模拟上游下运行。未验证任意项目编辑、命令执行或并行写入。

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
