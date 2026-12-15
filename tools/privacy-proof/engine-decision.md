# M0 引擎复用决策

这是历史决策。当前正式选取版本、文件和补丁以[双上游锁定清单](../upstream/README.md)为准，最新能力见 [RC17](rc17.md)。

2026-12-15 · [开发计划](../../docs/superpowers/plans/2026-12-14-sub2redact.md) · [原型与选型证据](../../docs/superpowers/specs/2026-12-14-sub2redact.md) · [当前验收范围](client-matrix.md)

**采用 Magpie 的规则扫描和可选的 AstrLink Guard 本地 CPU 推理。** 网关自己解析受支持的协议、执行策略、替换和还原。默认使用规则，增强模式按 Key 选择。服务端仍接触原文，漏检内容可能发往供应商。本决策适用于隔离候选版，不能证明生产流量已受保护。

## 为什么只复用扫描

原型在同一进程中让路由 A 替换邮箱，路由 B 再处理无关文字，随后调用原版 `Restore` 仍能还原 A 的标记。规则、规则加模型、再加词表三组均复现。这个实验验证了函数的共享状态，未证明原版网关发生过跨用户泄露。原版 [values](https://github.com/yetone/magpie/blob/v0.1.6462/internal/redact/redact.go#L826) 按标记找原文，[known](https://github.com/yetone/magpie/blob/v0.1.6462/internal/redact/known.go) 会把过去命中的值用于后续识别，`sent_file.go` 还支持持久化历史命中位置。路由和锁都不能代替还原授权。

- [scan.go](../../backend/internal/privacy/magpie/scan.go) 只取 [Places](https://github.com/yetone/magpie/blob/v0.1.6462/internal/redact/places.go) 的字节区间和类别，丢弃上游标记。该入口关闭模型和 `sent`，仍会读 `known`。因此内置包不调用 `Mask`、`Drawn`、原版 `Restore`，也不配置持久化路径。`rulememo.go` 仍按摘要共享规则命中区间。升级时须复核新增的全局写入。
- [chat.go](../../backend/internal/privacy/chat.go) 每请求创建 `Exchange`。在同一引擎实例内，协议族、用户、Key、模式及策略版本相同才复用相同值的稳定标记。使用随机引擎密钥和截取 128 位的 HMAC-SHA256，缺少有效身份时改用随机标记。重启后标记改变。同一作用域中重复的标记可被关联。
- 只在当前请求映射中精确还原，未知标记原样保留，检测到标记碰撞即拒绝。`Close` 清空映射并解除正文引用，无法保证物理擦除。[词表](../../backend/internal/privacy/words.go) 启动时按 `user_id` 加载，每用户最多 128 项，未实现组织级热更新。

## 版本、许可和文件差异

| 来源 | 实际使用与固定方式 |
|---|---|
| [Sub2API v0.2.29](https://github.com/Wei-Shaw/sub2api/releases/tag/v0.2.29) | 沿用网关、鉴权、渠道与计费。保留 [LGPL-3.0](../../LICENSE) 和 [GPLv3 正文](../../LICENSES/GPL-3.0.txt)。 |
| [Magpie v0.1.6462](https://github.com/yetone/magpie/releases/tag/v0.1.6462) · `4b1d81bd85e183ebbebe097a52c92f1b849547af` | 选取源码随本仓库固定，未在 `go.mod` 引入完整 Magpie。保留 yetone 的 [MIT 许可](../../backend/internal/privacy/magpie/LICENSE) 与原版 [THIRD_PARTY_NOTICES](../../backend/internal/privacy/magpie/THIRD_PARTY_NOTICES)，其中包括 `zhdict.txt` 使用的 jieba 词表声明。完整声明不代表所有组件均已编入网关。 |
| [AstrLink Guard v0.1.3](https://huggingface.co/QuantumNous/astrlink-guard) · [INT8 固定版本](https://huggingface.co/QuantumNous/astrlink-guard/tree/7216b6a3b897ef903d4b1ba367ae6fb95b0fa5e4/int8) | 模型 Apache-2.0，单独预装。`tokenizer.json`、`model_int8.onnx`、`model_int8.onnx_data` 共 37.15 MiB，研究机三文件与 [verify.go](../../backend/internal/privacy/magpie/internal/pii/guard/verify.go) 的大小和 SHA-256 相符。分发模型前另核对模型仓库中的许可和声明。 |

以本仓 `18d1bd7` 中的 [magpie 目录](../../backend/internal/privacy/magpie) 对照上述上游提交，统一换行后共 46 个文件。20 个相同，其余差异如下。

| 分类 | 文件及维护内容 |
|---|---|
| 仅改导入路径 10 个 | `internal/redact/` 下的 `crypto.go`、`dateword.go`、`fieldvalue.go`、`model.go`、`more.go`、`redact.go`、`rules.go`、`scrub.go`、`sent_file.go`、`shape.go`。 |
| 改动 8 个 | `internal/pii/guard/` 下的 `bert.go`、`guard.go`、`kernel.go`、`kernel_amd64.go`、`kernel_amd64.s`、`onnx.go`、`prep.go`、`tokenizer.go`。涉及权重加载、取消、CPU 调度和计算内核。 |
| 新增 8 个 | 顶层 `scan.go`、`guard.go`，`internal/redact/sub2redact.go`，`internal/pii/guard/` 下的 `verify.go`、`matmul_amd64.s`、`matmul_amd64_test.go`、`cancel_test.go`、`inference_test.go`。 |

原版 `json.go`、`writer.go` 随源码保留，实际由本仓 [native.go](../../backend/internal/privacy/native.go)、[response.go](../../backend/internal/privacy/response.go) 和 [structured_reply.go](../../backend/internal/privacy/structured_reply.go) 负责协议及分片还原。未移植原版 `internal/redact` 的 91 个测试文件，也未引入 Core ML 或 NPU 路径。原版测试与网关测试需分别保留结果。

## 增强模式的成本

[模型适配](../../backend/internal/privacy/model.go) 单独调用 `FindContext`。原型用 0.8 阈值，当前解码保留分数至少 0.5 的片段，再按标签和上下文决定替换或拦截，没有统一套用 0.8。两者的漏检、误拦数据不能直接合并。原型的 10 个样本中，模型补中了两个姓名和一个地址，公司名只在加入词表后命中，三组都漏掉示例域邮箱。

每次增强请求最多扫描 64 个不同非空字段、合计 8 KiB，每个检测器最多同时推理两次。模型缺失、请求超限或未获处理名额时拒绝增强请求。配置的模型校验失败会阻止启动。[RC8 回环测试](performance.md) 中，4 个并发 4 KiB 请求有一半返回 503，默认单核成功组 P95 为 4.174 秒。此后内核和调度已调整，旧结果不能用于推算新版本容量。若后续版本无法隔离全局状态，暂停多用户接入，再评估每请求独立进程的启动、模型加载、峰值内存及销毁时间。当前没有可比数据。

## 备选方案和升级回归

沿用[选型记录](../../docs/superpowers/specs/2026-12-14-sub2redact.md)中的证据分级。未接入第二套代理或第二个模型。

- [CosyRedactGateway](https://github.com/CassiopeiaCode/CosyRedactGateway/blob/c1ad7df/worker.js#L954) 和 [PasteGuard](https://github.com/sgasser/pasteguard/blob/9411754/src/masking/stream-restorer.test.ts) 均为 Apache-2.0。前者原项目 7 项流式测试通过，后者只查阅源码。两者用于设计请求隔离、跨分片和转义测试。
- [Wuming](https://github.com/taoq-ai/wuming/blob/861d355/adapter/replacer/consistent.go) 和 [packyme/privacy-filter](https://github.com/packyme/privacy-filter/tree/64b8de3/filter) 均为 MIT，分别参考实例级替换和离线规则。仅按文档初筛的 [pii-redactor](https://github.com/wangzhao-cs/pii-redactor)、[OpenAI Privacy Filter](https://github.com/openai/privacy-filter) 可作漏检对照。[Maskit](https://github.com/xiaYuTian11/maskit) 仅参考使用体验。没有同一批数据的性能或精度排名。

升级时将网关、Magpie 源码和模型分批验证。先在干净上游副本运行 `go test ./internal/redact/...`，核对上述差异和许可。模型换版还要复核分词、标签顺序、权重形状、摘要和各 CPU 路径的输出，再单独构建候选版。

1. 在仓库根运行 `python -B -m unittest discover -s tools/privacy-proof -p test_egress.py -v`。另用同一批合成请求比较纯回显、规则、规则加模型、再加词表四组。明文对照必须能检出，正常转发不能缺采样，拒绝必须有阻断证据且上游收包为零。
2. 在支持竞态检测的 Linux 上进入 `backend`，运行 `go test -race -count=20 ./internal/privacy/...` 和 `go test -tags unit ./internal/server/middleware ./internal/server/routes`。分别核对[百请求并发回显](../../backend/internal/privacy/evaluation_test.go)、[碰撞与关闭](../../backend/internal/privacy/boundary_test.go)、跨用户及跨 Key 交错还原、取消、词表、流式拆分和重试。
3. 对照[整栈验收](chat-pilot.md)、[留存检查](retention-matrix.md)、[质量](quality.md)及[容量](performance.md)记录重新采样。已参与修复的样本仅作回归，独立盲测需换样。出现跨请求还原、受保护原文外发或阻断后转发时停止该候选版，回到上一组已验证的程序、模型和策略。

### RC10 实际复验

在固定的 Magpie 工作副本，Go 1.27.5 下仅原版 `TestWriteJSONEscapedMatchesEncoder` 未通过。无效 UTF-8 的替换字符在当前 Go 编码器里占 3 字节，原来按 6 字节的转义表示处理。候选版在 `json.go` 同步适配实际编码和长度预估。用 Go overlay 只替换这一个源文件，保持原测试不变，256 个原版顶层用例全部通过。网关本身仍先拒绝无效 UTF-8。候选包另有 `encoder_test.go`。较早的文件差异清单不含这次修复或后续中文姓名偏移接口。

`TestPrivacyM0Comparison` 使用相同的八条合成请求。直接向回环上游发送时观察到八条明文。标准规则组转发七条，其中四条替换并还原，另阻断一条凭据。增强组转发六条，替换还原四条，凭据和超限各拒绝一条。增强加用户词表组转发六条，替换还原五条。另一个用户的普通词语不受该词表影响。保护组默认和显式策略路径结果一致，跨用户回显的标记无法恢复他人内容。

Linux 的 `go test -race -count=20 ./internal/privacy/...` 覆盖已启用的常规用例及本地模型，长跑测评按单独命令执行。[本地原型](localprobe/README.md)、[原版服务](../../deploy/magpie-privacy/README.md)和[网关验收](../../docs/DEVELOPMENT_PROGRESS.md)分别记录。原型使用随机标记，网关支持同作用域稳定标记。
