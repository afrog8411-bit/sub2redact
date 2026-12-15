# Cursor 自带 API Key 的兼容性核查

**2026-12-15，Windows，Cursor 实机待验。** 本机 PATH、常用安装目录、启动菜单和已安装程序登记均未找到可用的 Cursor 编辑器或命令行。未登录、未读取个人配置或用户项目、未接入生产或调用模型。下文区分已有网关测试、协议核对和待执行的验收。

## 原文先到哪里

在编辑器中启用自带 Key 并覆盖 OpenAI 地址时，典型路径是 **编辑器 → Cursor 后端 → Sub2Redact → 模型服务**。[Cursor 数据使用说明](https://cursor.com/data-use)明确说明后端会组装最终提示词。[官方支持对自定义地址的答复](https://forum.cursor.com/t/byok-custom-base-url-cursor-egress-still-gets-nginx-403-any-static-egress-ips/179400)也确认网关收到的连接来自厂商服务器。

因此把地址设成工作站的 `127.0.0.1` 无法完成这条链路的离线验收。网关只能处理抵达它的内容，原文可能已到达 Cursor，回复中还原的文本也会途经该后端。若要求原文留在本机，须在发送给 Cursor 前处理。[自带 Key 说明](https://cursor.com/docs/settings/api-keys)将 OpenAI 支持范围限定在标准非推理聊天模型，Tab 补全另走内置模型。不能据此宣称 Agent、补全或索引均受网关保护。

## 可以核对的 Chat 范围

参照 [OpenAI 开源 SDK 的请求类型](https://github.com/openai/openai-python/blob/main/src/openai/types/chat/completion_create_params.py)和[函数工具类型](https://github.com/openai/openai-python/blob/main/src/openai/types/chat/chat_completion_function_tool_param.py)核对合成请求。下表只描述网关的保护范围，未采集 Cursor 实际请求。

| 项目 | 边界与依据 |
| --- | --- |
| 文本和流式回复 | 两个 POST 路径 `/chat/completions`、`/v1/chat/completions` 有 [JSON 和 SSE 入口测试](../../backend/internal/server/middleware/privacy_test.go)。[文本测试](../../backend/internal/privacy/chat_test.go)覆盖字符串、文本块与重复值。[回复测试](../../backend/internal/privacy/response_test.go)覆盖跨分片还原、多个选项和 `[DONE]`。 |
| 工具与多轮 | [合成协议用例](../../backend/internal/privacy/native_test.go)覆盖 `developer`、嵌套 `tools[].function`、`tool_choice`、`parallel_tool_calls`、`stream_options.include_usage` 及关联的 `tool_call_id`。[RC9 验单](rc9-verified.json)的 `tool_replay` 对应 [Python 两轮测试](stack_smoke.py)，验证跨 Key 被拒、同 Key 文本还原。工具参数仍含标记，依赖真实邮箱或路径的工具可能执行失败。 |
| 字段限制 | [Chat 校验](../../backend/internal/privacy/native.go)拒绝顶层 `input`、`reasoning`、`metadata`。`reasoning_effort` 仅接受 `none/minimal/low/medium/high/xhigh`。图片块、重复 JSON 键、无效函数参数 JSON、缺少 `tool_call_id` 的工具结果均有拒绝用例。 |
| 结构化输出 | RC10 的 `response_format.type` 支持 `text`、`json_object` 和[受限的 `json_schema`](../../backend/internal/privacy/structured.go)。Chat 将 `name` 和 `schema` 放在 `response_format.json_schema` 内，Responses 将它们放在 `text.format` 内。不能混用两种结构。 |

`json_schema` 要求根类型为 `object`，允许受限的嵌套属性、数组、枚举和本地引用。外部引用、根级 `anyOf`、`additionalProperties: true` 等结构会被拒绝。描述文本可以替换，命中保护规则的固定枚举值会触发阻断。[结构校验用例](../../backend/internal/privacy/structured_test.go)和[回复用例](../../backend/internal/privacy/structured_reply_test.go)还覆盖两种协议的格式差异，以及只还原 JSON 字符串值、保留字段名的行为。

官方支持曾确认部分组合会向 Chat 路径发送 [Responses 的 `input` 和扁平工具](https://forum.cursor.com/t/cursor-agent-sends-responses-api-format-to-chat-completions-endpoint/153019/3)，也有[误发 `reasoning` 对象的记录](https://forum.cursor.com/t/byok-gpt-6-2-fails-with-unknown-parameter-reasoning-when-using-the-official-openai-base-url-override-workaround-confirmed/180605)。这些是特定版本的兼容风险。独立的 Responses 入口需要完整历史，不能靠改路径恢复 `previous_response_id` 指向的数据。

## RC10 已有的本地证据

[客户端矩阵](client-matrix.md)记录了 `rc10-errors-stack.json` 的构建摘要及环境。以下是 [Python 整栈测试](stack_programming.py)的结果，覆盖网关接收请求到模拟上游返回的过程。

| 试验 | 结果 |
| --- | --- |
| 四种协议错配，各测两个 Chat 入口 | 仅有 `input`、同时带 `messages` 和 `input`、带顶层 `reasoning` 对象、使用扁平函数定义。共 8 次返回 422，模拟上游收到 0 次 |
| 两轮流式函数调用 | 首轮 `/chat/completions` 收到两个交错分片的 `delta.tool_calls`，按索引拼接后 ID 和参数标记正确。第二轮 `/v1/chat/completions` 发送两个合成工具结果，出站替换邮箱，回复跨分片还原。每轮核对[用量末块与结束标记](https://github.com/openai/openai-python/blob/main/src/openai/types/chat/chat_completion_stream_options_param.py)，共 2 条用量 |
| 结构化结果与异常 | 合规 `json_schema` 返回可再次解析的 JSON，保留引号、反斜杠和换行。把敏感邮箱加入枚举后返回 403，零出站。另一次流中途失败，已发出的部分文本没有重复，客户端收到通用错误，未暴露模拟供应商的错误原文 |

工具结果由脚本构造，未真实执行 `lookup`，也没有测到 Cursor 如何解析工具增量、显示网关拒绝或处理重试。

## 复验与剩余条件

1. **离线协议回归。** 在依赖已缓存的隔离环境，从仓库根目录打开临时 PowerShell 窗口运行以下命令，完成后关闭窗口。这些命令只复跑已有 Go 用例。整栈回放另见[部署验收](chat-pilot.md)。

   ```powershell
   $env:GOPROXY = 'off'
   $env:GOTOOLCHAIN = 'local'
   go -C backend test -mod=readonly -count=1 ./internal/privacy ./internal/server/middleware -run '^(TestChatPrivacy|TestNativeChatTools|TestNativeChatTextShape|TestRejectUnverifiedFields|TestNativeChatReject|TestPrivacyToolReplay|TestPrivacyReplyJSON|TestPrivacyReplySplit|TestPrivacyChatIngress|TestStructured.*|TestPrivacyInboundStreamError)$'
   ```

2. **本地整栈回放。** 由 [stack_smoke.py](stack_smoke.py) 调用上面的协议脚本，核对新验单中 `programming` 和 `output_check` 的各项结果。保留构建摘要与测试时间，单独标明 Cursor 未参与。
3. **另行实机验收。** 仅在获准使用厂商后端的独立测试环境进行。使用空白临时项目、合成值、短期测试 Key、厂商可达的隔离 HTTPS 网关和无外部转发能力的模拟上游。分别记录版本、模型、聊天或 Agent 模式、实际路径、字段名、出站次数、明文命中数及界面结果。先确认模拟上游只见替换值、聊天界面正确还原，再核实只读工具是否实际执行并完成第二轮。网络超时、只验证 Key 成功或只见 HTTP 200 均不足以通过。用后撤销测试 Key 并关闭测试入口。

在获得编辑器侧和网关侧的对应证据前，Cursor 仍为实机待验。
