# RC13 图片和附件使用范围

RC13 是隔离环境验证的候选版本。部署后服务端会先收到客户端发来的原始内容。文本识别可能漏检或误判。图像只清理上传文件元数据，**画面中的文字、人脸和其他可见信息均会发给上游**，没有 OCR 或像素遮挡。生成结果的图片也不做像素处理。需要像素隐私时请在本地裁剪或遮挡后再上传。

| 入口 | 已适配范围 | 限制 |
| --- | --- | --- |
| `/v1/images/generations`、`/images/generations` | GPT Image 标准参数，支持 JSON 和表单，扫描提示词 | 只恢复可见的 revised_prompt，不把原文写入生成图像或工具参数 |
| `/v1/images/edits`、`/images/edits` | multipart 文件、JSON 内联图片、mask 和 markup，重建上传文件名 | 不接受远程链接、异步任务、批量任务或未适配的模型和参数 |
| Chat、Responses、Messages | 用户消息内联静态图，Chat 和 Responses 的 UTF-8 .txt、Messages 的 text/plain 文档 | 纯文本单文件 256 KiB，至多 16 个附件，不接受外部文件 ID、远程下载、PDF、压缩包 |
| Gemini 原生及 antigravity 别名 | generateContent、streamGenerateContent、countTokens，支持标准多轮、系统指令、部分工具和内联图片及文本 | 拒绝远程 fileData、cachedContent 及不透明 thoughtSignature 等字段。带签名的工具历史可能无法续接 |

- 文件支持 PNG、JPEG、WebP。单图不超过 16 MiB，宽高各不超过 8192，面积不超过 16,777,216 像素。并行解码最多两份，过载时拒绝。重新编码可能影响 JPEG 画质、EXIF 方向和颜色。WebP 会转成 PNG。
- 带附件的已知长度未压缩请求及图片接口最多 32 MiB，仍受外层网关、内存预算及上游限制。Chat、Messages、Responses 和 Gemini 未知长度或压缩请求保留 2 MiB 上限。纯文本部分不超过 2 MiB。增强检测仍受原文本预算限制。图片及 Gemini 响应单帧最多 64 MiB。对未适配的请求返回错误，禁止改用原文自动重试。
- 迁移 256 扩展每日统计约束。保持原有按用户和密钥选择保护策略的逻辑。原版部署如需使用指定图片账号，须先核实分组配置，迁移不自动选账号。
- [隔离测试](rc13-media.json)使用合成邮箱、PNG、临时 PostgreSQL 16 和 Redis 8，模拟上游只在本机回显。测试从上游 v0.2.29 进入候选版，两边各完成一次图片生成、一次表单编辑和一次 Gemini 普通请求。候选版两次图片请求都由组内指定的专用图片账号结算。额外测试凭据拦截和远程资源拒绝。未测试付费模型出图质量、线上自定义构建、真实客户端全量参数、真实缓存命中或线上并发。
- 复测环境同[升级手册](handoff.md)。在仓库根目录执行 `python3 -B tools/privacy-proof/media_smoke.py 原版Linux程序 RC13Linux程序`。固定版本和迁移文件须匹配，脚本自行创建并清理临时环境。
