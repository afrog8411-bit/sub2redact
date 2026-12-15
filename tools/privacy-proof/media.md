# RC15 文本脱敏与附件转发

本页描述默认行为。开启 [图片 OCR](ocr-install.md) 后，上传图片会在转发前识别并遮挡命中的文字，远程图片会被拒绝。普通文件附件继续原样转发。

本站对已支持的消息正文和图片提示词做文本脱敏。混合消息里的图片和附件独立转发，**文件字节、文件名、图片元数据、画面信息和文本文件内容可能原样到达模型供应商**。不执行 OCR、图像转码、文件内容扫描或附件内部凭据拦截。链接及其查询参数也可能对供应商可见。识别可能漏检或误判。

| 入口 | 处理范围 |
| --- | --- |
| Images 同步生成与编辑 | 扫描 prompt，恢复可见的 revised_prompt。编辑支持 multipart 文件、JSON 图片字段、mask、markup。重建 multipart 边界和必要的表单头，保留文件内容。 |
| Chat、Responses、Messages | 支持用户消息的图片和文件块，含 Base64、内联 PDF、文本文件、受支持的 HTTPS 链接及 Messages 文本型文档。文件内容不参与匹配或还原。 |
| Gemini | generateContent、streamGenerateContent、countTokens 支持 inlineData 和带 MIME 类型的 HTTPS fileData。文本 parts 独立检查。 |

- 附件仍要符合接口结构、大小和授权要求，具体媒体支持取决于上游。未开放共享账号下的任意文件 ID、隐式会话、异步图片任务及不透明的思维签名。隐私模块不主动下载远程文件。
- 沿用 RC13 请求体预算。已知长度未压缩的媒体请求及图片接口最多 32 MiB，图片编辑单图最多 16 MiB。其他接口未知长度或压缩请求仍限制为 2 MiB。还受网关总预算和供应商限制。
- [原版与 RC15 默认策略对照](rc15-media.json)覆盖图片生成、同组专用账号编辑和 Gemini 请求，检查合成邮箱在提示词被替换，同一邮箱在 PNG 元数据、上传文件名和文本附件里保留。检查回复还原、凭据与非法引用阻断、用量对账。使用隔离数据库和回环模拟上游，未测试真实供应商或线上流量。复测环境同[切换手册](handoff.md)，运行 `python3 -B tools/privacy-proof/media_smoke.py 原版Linux程序 RC15Linux程序`。
