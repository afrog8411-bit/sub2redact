# 内置 Chat 脱敏试点

仅在隔离测试实例使用合成数据。该版本使用本仓源码构建，官方 Sub2API 镜像没有此开关。将 `GATEWAY_CHAT_PRIVACY_PILOT=true` 传给后端进程，或使用配置项 `gateway.chat_privacy_pilot`，重启后生效。默认关闭。主 Compose 文件已透传变量。与独立 Magpie 入口分开测试，防止双重替换。

## 行为

- 开启后所有访问该网关的 Key 使用相同策略。仅放行 POST `/v1/chat/completions` 和 `/chat/completions` 的受支持 JSON 文本。另允许 GET `/models`、`/v1/models`、`/v1/usage`、`/v1/sub2api/billing`。其他网关入口返回 422。试点不覆盖管理面、其他应用接口和外围代理。
- 只接受 system、developer、user、assistant 的纯文本或 text 数组，同一消息的文本段合并后扫描。允许基础采样参数、流式及用量选项。工具、图片、未知字段及查询参数会被拒绝。正文上限 2 MiB。响应 JSON 或单行 SSE 缓冲上限 8 MiB，超过时可能中断回复。
- 复用 Magpie 的规则扫描。邮箱、电话等允许类别在单次请求中用随机标记替换，其他命中拒绝并返回 403。只在成功响应的普通文本中还原。原文可能漏检，中文模型未启用。新请求使用新标记，可能降低前缀缓存命中。服务端仍能接触原文。
- 本地测试覆盖模拟鉴权、分组预读、Ops 包装、回环 HTTP 模拟上游和响应分片。未验证生产渠道、真实计费、日志数据库留存及所有自定义头。不要将试点描述为全站已上线。停用前先停止试点流量，关闭开关后会恢复上游原有行为。

## 复现

从 backend 目录运行 `go test -tags unit ./internal/privacy/... ./internal/server/middleware ./internal/server/routes ./internal/config -count=1`。其中 TestPrivacyLoopbackProvider 使用两个模拟 Key，检查上游未收到两个测试邮箱，第二个请求不能还原第一个请求的标记，命中合成密钥时没有出站请求。

## 第三方代码

`backend/internal/privacy/magpie/internal` 来自 [Magpie v0.1.6462](https://github.com/yetone/Magpie/tree/4b1d81bd85e183ebbebe097a52c92f1b849547af/internal)，包含 redact、lazyre 和 steady 三个包的非测试源码及词表，仅调整内部导入路径。MIT 许可与 THIRD_PARTY_NOTICES 保留在 magpie 目录。适配层只调用 Places，避免使用上游进程级的可逆映射。升级时重新比对来源并复跑测试。
