# 受保护文本接口的留存核查

[RC10 Windows 功能验单](rc10-verified.json) · [审核存储复验](rc10-audit-stores.json) · [交付与边界](../../docs/DEVELOPMENT_PROGRESS.md)

在候选版上，保护请求的重复风险命中不再将普通 SHA-256 写入常规诊断或公开错误。独立存储复验包含四项。向临时 Redis 写入合成风险记录，用相同密钥重建缓存对象，验证可查、可删和可重新登记，再检查数据库导出、未压缩 RDB 与增量 AOF。未检出输入样本及其普通摘要。验证未覆盖命令跟踪、跨站点备份和既有历史记录。

2026-12-15，RC10 候选以 `221938e` 为复审基线。下文区分首轮静态复审、修复后的定向验证、隔离环境中间记录和 RC9 历史验单。未接触生产及客户数据。代码路径默认相对 `backend/internal/`，脚本与归档验单相对本文所在目录。

**结论**　网关会收到原文，回复在写回客户端时还原。已查路径未发现还原结果写回运营错误采集。中间记录显示，指定合成标记在已检查的日志、数据库、Redis 和恢复后的备份中均未检出。兼容通道风险在 `0c0957e` 修复，已运行定向测试。下文保留发现问题时的基线、条件与未覆盖的生产环境风险。

**修复后复验**　使用模拟提供方执行 `TestProtectedGemini*`、`TestAntigravityPrivacy*`、`TestMalformedToolLogsOmitContent`、`TestGatewayPrivacyFailoverDecision` 和 `TestProtectedMessagesExhaustedRuleUsesStatusOnly`。错误映射、重试和耗尽、返回日志、异常工具日志、后台规则判断以及冷却键测试通过。未调用真实供应商。

新写入的风险指纹以 HKDF 派生的站点密钥计算 HMAC-SHA256，保留全站重复阻断语义。旧集合使用原摘要，兼容查询会把该摘要发送给 Redis。应用内的受保护审核队列使用另一把派生密钥。所有实例须长期保留同一 `TOTP_ENCRYPTION_KEY`。站点持有密钥，仍能解密在途任务。数据库凭据、账号联系信息、认证日志和计费记录各有自己的用途及留存周期。

本报告只覆盖受保护的模型请求。登录、支付和站点管理另有数据处理路径。前端 Stripe 与 Airwallex SDK 在相应支付视图中动态加载，隐私验单不能用于推断支付服务商的留存。站点若启用外部内容审核，仍需单独说明审核目的、接收方和留存边界。

## 六次提交的核查范围

| 提交 | 与留存有关的变化 |
| --- | --- |
| `18d1bd7` | 保护请求头、压缩输入、响应分帧、Messages 计数和取消流程。 |
| `8aa5dc9` | 前端 `useKeyPolicies` 按账号维护策略和版本，切换账号时作废在途读取。策略界面不提供正文留存证明。 |
| `132ca19` | 增加 Responses 输入计数、结构化响应和错误处理，清理运营快照和计费中的可选上游追踪字段。 |
| `b51e757` | 提示词审核队列加密，数据库写入前去除正文、预览和扫描证据，加载配置时强制关闭上游错误正文日志。 |
| `a9411d8` | 收紧内容审核、通知、OpenAI 及 Anthropic 转发诊断、账号状态和推理摘要缓存。 |
| `221938e` | 修改镜像构建并发、版本标签和前端构建流程。单凭此提交无法确认中间记录对应哪一镜像。 |

## 保护范围与数据流

- `server/middleware/privacy.go` 的 `privacyProtocol` 覆盖 Chat 的 `/v1/chat/completions`、`/chat/completions`，Responses 的 `/v1/responses`、`/responses`、`/backend-api/codex/responses` 和以上三个精确的 `/input_tokens` 子路径，Messages 的 `/v1/messages`，以及 `/v1/messages/count_tokens`、`/messages/count_tokens`。Responses WebSocket 由 `PrivacyWebSocket` 逐轮转入相同 POST 链。此处只讨论这些入口。
- `server/router.go` 的 `PrivacyCorrelation` 先去除客户端两个请求 ID，再由 `RequestLogger`、`ClientRequestID` 生成关联号。`SessionBindingContext` 在鉴权和头部检查前就取得 IP、规范化后的 User-Agent。认证、网络访问控制仍需原始输入，不能承诺网关未见原值。
- `server/routes/gateway.go` 的 `RegisterGatewayRoutes` 先装入 `PrivacyResponse`，鉴权后运行 `PrivacyWithPolicy`。`protectRequestHeaders` 删除 Cookie、Referer、追踪头和部分 SDK 元数据，`Engine.ClientScopeID` 按进程、用户、密钥和字段隔离会话标识。其他协议头经 `ClientHeaderAllowed` 检测，认证、网络及部分传输头例外。通过检测的普通文本仍可能保留，不能把所有头当作匿名数据。
- `PrivacyWithPolicy` 将扫描结果放入 `requestmodel.ResetRequestBody`、`req.GetBody` 和 `gin.BodyBytesKey`。后续路由、重试和拒绝回退以此为起点。原文与替换表在网关进程内存在。`Exchange.Close` 清表并释放正文引用，不保证内存覆盖、转储或代理缓存清除。
- `privacy/response.go` 的 `Writer.Write`、`drain`、`visibleText`、`send` 处理成功 JSON 和 SSE，恢复后的输出写往外层客户端连接。非成功状态不执行还原。两种计数请求绑定不含映射的 `Exchange`。`privacy_ws.go` 的 `privacyWSTurn` 负责把响应发回 WebSocket。客户端、反向代理及链路上有权限查看回复的组件都可能看到还原结果。

`PrivacyResponse` 同时设置 Gin 标志并调用 `WithPrivacyProtection`。`GuardUpstreamFailure` 根据上游错误状态决定是否替换 HTTP 错误正文，`failureEnvelope` 检查 JSON 或 SSE 的错误外层，`Writer.safeFailure` 输出固定协议错误。这个写回阶段不能清除在它之前已交给日志、缓存或异步任务的文字。

## 九个留存面的复审

“整栈”指下文的 RC10 隔离中间记录。“有用例”仅说明找到了检查相应分支的测试代码。未获得单独运行结果的用例不算实测通过。

| 观察面 | 当前保护及保留内容 | 已有证据 | 剩余边界 |
| --- | --- | --- | --- |
| 1. 访问日志与请求追踪 | `PrivacyCorrelation` 移除客户请求号。`RequestLogger`、`Logger` 可记录新关联号、IP、路径、状态、时延、平台、模型、账号。`RequestBodyReadFailure.LogFields` 使用分类和长度。 | 整栈 `metadata_checked=true`，`verify_metadata` 检查四组不安全请求头被拒绝且零转发。实际应用文件日志检查到一段。 | 普通 User-Agent、IP 和模型等仍可能关联用户。`Logger` 还有 `c.Errors.String()` 分支。外部追踪、崩溃转储和真实轮转文件没有独立记录。 |
| 2. 运营错误及明细 | `OpsErrorLoggerMiddleware` 在获取响应捕获器前跳过保护请求。`logOpsRecoveredUpstream`、`logOpsStreamErrorValue` 也跳过。`setOpsUpstreamError`、`appendOpsUpstreamError`、`markOpsStreamError` 留分类和状态，去掉上游文字、响应体及可变头。`ListRequestDetails` 仍读用量与错误表。 | 有 `TestPrivacySkipsOpsCapture`、`TestPrivacyOpsSnapshots`。数据库导出未命中合成标记，属于间接证据。 | 没有逐场景的错误表写入计数或历史记录清理证明。此处跳过捕获不会阻断系统日志。 |
| 3. 系统日志、仪表和调试 | `gatewayContentDebugAllowed`、`captureClaudeMimicDebug`、`logClaudeMimicOnError` 阻断保护请求的完整快照和提示预览。`openAIUpstreamLogField`、`protectOpenAIForwardError`、`gatewayReportedError` 限制部分提供方的错误传播。`OpsSystemLogSink.shouldIndex/flushBatch` 仍能把警告、错误、审计和可选访问日志写入数据库。 | 整栈查了标准输出、错误输出和应用文件，模拟了 OpenAI Chat 的 429、503 和 SSE 错误。有 `TestGatewayAnthropicPrivacyDebugDisabled`、`TestProtectedOpenAIErrorLogs`。 | Gemini、Antigravity 后续修改见下。普通日志的 `logredact` 不保证删除任意业务正文。该次没有多段轮转或外部日志平台证据。 |
| 4. 隐私统计和计费 | `privstats.Record` 提交用户、日期、协议族、动作次数、命中数、耗时，按七天窗口清理。`optionalUsageTrace` 让 `RecordUsage` 和 `buildRecordUsageLog` 在保护模式下跳过可选响应头。`resolveUsageBillingRequestID` 和计费指纹仍服务于去重。 | 整栈核对计费次数、统计和恢复摘要。有 `TestPrivacyUsageTrace` 检查指定响应头配置。 | 主计费标识、模型、IP、User-Agent、用量和业务 ID 仍可留存。没有逐列证明全部号段和指纹不可关联。 |
| 5. 风控、告警与邮件 | `moderationContext`、延迟账号检查和审核工作线程传递保护标记。`ContentModerationService.buildLog` 清空摘录和错误，`MarkOpsCyberPolicy`、`recordCyberPolicyIfMarked`、`RecordCyberPolicyEvent` 移除策略事件中的上游文字。`buildOpsAlertDescription` 用指标、范围和窗口。 | 有 `TestContentModerationPrivacyCheck`、`TestContentModerationPrivacyDetachedRecords`、`TestContentModerationPrivacyPostUpstream`。提示词审核存储另有直接记录，见下。 | 明细仍可能包含账号标识、收件地址、类别和次数。没有实际 SMTP、模板归档、外部告警或审核服务的留存记录。 |
| 6. 账号冷却、熔断及调度快照 | `protectUpstreamDetails` 检查网关配置或上下文。`handleAuthError`、`handleOpenAI403` 使用固定分类。`triggerTempUnschedulable`、`ObserveOpenAIAPIKeyHealthFailure` 在写入账号、模型冷却及 Redis 前调用 `retainedTempUnschedState`。 | 整栈模拟 429 后换次重试，导出未命中标记。有 `TestRateLimitPrivacy403LogsAndEscalation`、`TestRateLimitPrivacyTempRule`、`TestOpenAIAPIKeyHealthBreakerPrivacy`。 | 一次 429 不证明 403 升级、临时规则、熔断阈值和旧缓存均被实际触发。历史状态、备份及 AOF 不随新写入规则自动清除。 |
| 7. 常规会话、审核队列和指纹 | `SetSessionAccountID` 存会话到账号的映射，`SetCyberSessionBlocked` 存阻断键、范围和长度索引，`RecordFlaggedInputHash` 使用 Redis 集合。审核队列使用 `RedisPayloadStore.Set` 加密写入。 | 提示词存储中间记录直接检查队列、数据库和跨任务解密拒绝。整栈 `prefix.isolated=true` 是跨用户前缀隔离证据。 | 审核任务在解密后可被工作线程读取。命中指纹写入处未设过期时间，队列的 30 分钟上限不适用于这些集合、AOF 或备份。 |
| 8. Responses 兼容缓存 | `nativeRequest.read` 强制 `store=false`，`resolveGeminiResponsesPreviousHistory` 据此关闭会话保存。`responsesChatOptions` 让保护请求或 `store=false` 跳过旧推理缓存读取，也跳过输入、JSON、SSE 和结束帧的摘要回写。 | 有 `TestProtectedOpenAIReasoningCache` 覆盖流式与非流式。整栈 Redis 标记未检出只是间接证据。 | 没有针对真实 Redis 推理项键、旧数据和断连排空的单独记录。上游缓存由提供方管理。 |
| 9. 代理、备份和外部服务 | `nginx-fixture.conf` 对指定 Chat 入口采用精简访问日志并关闭缓冲。`restore_fixture` 恢复 PostgreSQL 备份后重新导出。`OpenAICompatibleScanner.Scan` 可向配置的审核端点发送片段。 | 整栈检查 7 条代理访问日志和错误日志，包含 502 故障。恢复后 48 条用量、1 条策略、4 行统计，用量和策略摘要一致。 | 代理只覆盖夹具入口与故障探针。实际负载均衡、其他协议代理、客户终端、审核端点、第三方模型和远端历史备份未核验。 |

## 提示词审核存储

初查时，`PromptSnapshot.Redacted` 只清 `ScanText`，`insertEvent` 可写最多 65,536 字符的 `full_prompt`。异步队列曾直接保存供扫描的文字。当前保护位于写入边界，不能只看该结构体或工作线程是否还有正文。

- `backend/cmd/server/wire_gen.go` 调用 `ProvideAuditProtection`、`ProvideAuditRepository`、`ProvideAuditPayloadStore`。`PostgreSQLRepository.CreateStagingWithCapacity/Complete/RecordBlocking` 经 `storageSnapshot` 清除正文、预览、用户名、邮箱、密钥名称和组名。`storageResult` 去掉扫描证据及未知类别。初次写入按用户和密钥生成 HMAC 指纹。决策、分数、长度及标识仍可保存。
- `securityaudit/privacy_storage.go` 分别派生队列加密和指纹密钥。`RedisPayloadStore.Set/Get` 使用带随机数的 AES-GCM，把任务键作为认证附加数据，有效期上限 30 分钟。读取时不回退到旧明文。`Runner.processJob` 会在内存中解密并重建扫描文字。外部审核请求没有因此消失。
- 此结论适用于服务端注入的仓库。`NewPostgreSQLRepository` 单独构造时缺少保护对象，`storageSnapshot` 的兼容分支只走 `Redacted`。后续新增入口要沿用同一注入方式。队列换了键前缀，旧明文数据、既有事件、导出和备份需另查。部署密钥变化会影响在途任务的可解密性。

## 兼容通道的历史发现与修补

以下三项描述提交 `221938e` 时的代码，行号以该提交为准。仅在入口选到相应提供方并进入错误分支时成立。这里涉及上游回显或其他自由文本，未发现它们是网关在回复端还原的文字。

1. **Antigravity 重试。** `service/antigravity_gateway_retry.go` 的 `antigravityRetryLoop` 第 710、724、751 行把响应前 200 或 500 字节写入普通日志。第 724 行还记录上游地址。`antigravity_gateway_claude.go` 第 408 行记录上游配置错误消息。`antigravity_gateway_compat.go` 的 `writeMappedAntigravityCompatError` 第 608 行把消息放入返回错误。此类输出不受关闭通用错误正文开关的保护。
2. **Gemini 兼容转发。** `service/gemini_messages_compat_service.go` 第 966 行直接记录配置错误，`writeGeminiMappedError` 第 1961、2078 行可向上返回消息。`gemini_chat_completions_compat_service.go` 的 `writeGeminiOpenAIMappedError` 会把部分 400 和其他错误的文字传给 Chat 或 Responses 写回函数，后者也可返回该文字作为错误。
3. **处理器会再次记录返回错误。** 入口见 `handler/gateway_handler.go` 第 525、1089、1096 行，`gateway_handler_chat_completions.go` 第 455、465 行和 `gateway_handler_responses.go` 第 506、516 行。相应的 `zap.Error(err)` 进入普通日志，可能被系统日志索引。建议分类与重试继续使用单次请求内的原始错误，写日志或向外层返回时只保留状态和固定分类。针对三个协议分别用模拟提供方触发配置错误、429、可重试 5xx 和重试用尽，复查应用日志、系统日志、用量与账号状态。

**后续工作区修补。** `geminiForwardContext`、`protectGeminiForwardError` 保护 Gemini 三个入口的下游上下文与返回错误，`logGeminiProjectConfigFailure` 跳过上游配置错误文字。Antigravity 转发和重试使用 `antigravityRequestContext`、`antigravityDiagnosticBody`、`antigravityDiagnosticModel` 和 `protectedGatewayFailover`，显式屏蔽诊断中的响应体及上游模型文字。`gatewayClientErrorMessage` 对兼容错误使用固定消息。以上是静态复核，需将对应版本和回归结果随正式验单归档。

**冷却键已补验证。** `parseAntigravitySmartRetryInfo` 可从上游错误的 `details[].metadata.model` 获取字符串。修复前，模型名可作为 `accounts.extra.model_rate_limits` 下的键，并同步到调度缓存。保护模式下的 `antigravityRateLimitModel` 只认可本次请求、明确配置或内置映射中的型号。未知值改用本地映射，保留冷却时间与账号切换。没有上游真实回显正文到此字段的证据。

## RC10 中间验证记录

两份记录均标注 `isolated_synthetic`。它们尚未作为正式发布验单归档。记录没有提供与以上六条提交一一对应的构建证明。

- **`rc10-audit-result.log`** 对应 `audit_store_check.py`，记录 3 项检查。同步、异步事件写入，队列加密、跨任务拒绝及有效期检查均为真。`pg_dump`、Redis RDB 和增量 AOF 未发现指定标记。测试代码分别为 `TestPrivacyAuditStoredPayload`、`TestPrivacyAuditNoStoredText`、`TestPrivacySnapshotProjection`。这些是存储层的直接检查，未运行完整外部审核链。该记录未列测试二进制摘要与运行时间。
- **`rc10-errors-stack.json`** 记录时间为 2026-12-15 04:46:58 UTC，可执行文件 SHA-256 为 `f6b157cb4f1229fc881427d4a757e48947ab3f4fb20862f2dc8fe6dd95e247d6`。`markers_absent=true`，覆盖标准输出与错误、数据库导出、Redis RDB 和增量 AOF。另记 `application_log_parts=1`、备份恢复、代理检查通过。`container_image` 和 `soak` 为空。不能据此确认发布镜像或持续负载结果。
- [整栈脚本](stack_smoke.py) 的 `check_gateway_logs` 会扫描实际日志目录，支持 gzip 分段。当前记录只有一段，不能据此确认真实轮转。模拟 Chat 的压缩请求分别经历 503、429，每种两次尝试、各一行用量。[编程场景脚本](stack_programming.py) 检查结构化回复还原、受限枚举拒绝、流式错误替换、工具交错与两轮调用。
- Messages 计数两个入口合计转发 2 次，拒绝 4 次，用量增量为零。Responses 三个别名均走本地计数，共 3 次成功、6 次拒绝，未覆盖真实上游计数。WebSocket 三个别名合计 6 轮成功、6 次拒绝，新增 6 行用量。`TestPrivacyInputTokensLoopback`、`TestPrivacyCountTokensLoopback` 有单独路由用例。
- 这些扫描按有限合成标记匹配。未包含的普通正文、不同编码、分片、异步队列迟到的写入及外部副本仍属未验证。正式归档时应分别列出实际版本、可执行文件或镜像摘要、已接入观察面和未接入项。

## 历史发现与 RC9 对照

初查时，调试快照可写完整脱敏后正文，Claude 模拟调试可写系统提示前 300 字节。内容审核可写前 240 字符，403 原因可取前 512 字节，临时冷却和熔断最多取前 2,048 字节。Responses 转 Chat 曾按推理项保存摘要七天。当前保护和核查边界见上表，以上历史路径不能据此推断发生过真实客户数据泄漏。

- [RC9 留存验单](rc9-retention.json) 和 [RC9 代理故障验单](rc9-outage.json) 标明 `isolated_synthetic`，可执行文件 SHA-256 为 `7432fcfeb8e2ca9f80113c4a07db8f2a6793a316c0d7b4df958d4bb139f0a7ef`。两者记录标准输出与错误、PostgreSQL 数据导出、Redis RDB 和 AOF 的样本检查，`markers_absent=true`，重试两次、计费一行。备份恢复显示 37 条用量、1 条策略、4 行统计，策略和用量摘要一致。故障验单另记 7 条代理访问记录，包含 502，且读取了错误日志。
- [RC9 持续运行验单](rc9-duration.json) 可补充并发样本，不能代替上面两份的备份及代理证据。[整栈脚本](stack_smoke.py) 和 [Redis 检查脚本](stack_real_redis.py) 展示当前检查方法。后者在独立实例关闭 RDB 压缩，检查 `dump.rdb` 与增量 AOF 的字节串。扫描无法排除其他字符编码、片段、未列入的日志或采样窗口之后的写入。[导出检查工具](verify_retention.py) 需要六类导出和独立阳性对照，工具存在本身不构成执行证据。
- 单独注意应用文件日志。`config/config.go` 默认启用 `log.output.to_file`，`pkg/logger/options.go` 的 `resolveLogFilePath` 可解析到 `DATA_DIR/logs/sub2api.log`。RC9 的 `stdout_stderr` 指重定向的 `app.log`。验单未单列应用文件、轮转日志及调试文件，不能据此认定均已扫描。

### 后续隔离复验

把合成标记分别放在应被替换的原值、允许通过的普通正文、仅由模拟上游产生的错误、推理摘要和仅在客户端还原后出现的完整短句。先确认正确的出站与客户端正例，再等待异步任务完成，对所有已接入观察面做反向检查。特别核验兼容通道、断连、规则命中、冷却与熔断、外部审核和隔离通知收件器。没有实际接入的观察面标记为未验证。
