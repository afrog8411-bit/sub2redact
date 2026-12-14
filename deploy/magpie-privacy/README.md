# Sub2API + Magpie 隐私试点

这是可选 Docker Compose 叠加配置。它复用官方 Magpie 0.1.6462 的规则、占位符和协议处理；不修改 Sub2API 核心、数据库或现有入口。该配置只适用于使用同一 Compose 项目的 Sub2API，请在测试环境先试。官方发布：https://github.com/yetone/magpie/releases/tag/v0.1.6462 。

在已经配置好测试环境变量和数据库之后，从 deploy 目录执行：

```sh
docker compose -f docker-compose.yml -f docker-compose.magpie-privacy.yml config --quiet
docker compose -f docker-compose.yml -f docker-compose.magpie-privacy.yml up -d magpie-privacy
```

用 Magpie 官方工具，在该容器内新建一个自定义 API Key 供应商。测试 OpenAI Responses 时填 `responses=http://sub2api:8080/v1`；测试 Anthropic Messages 时填 `anthropic=http://sub2api:8080`；按所测试的协议、受限测试令牌和真实模型 ID 配置，不登录模型厂商订阅，也不要复用生产管理员凭据。另建仅允许所测模型的 Magpie 客户端令牌；令牌不要写进 Git、命令历史或报告。具体安全配置参见 https://usemagpie.ai/docs/zh/docker 和 https://usemagpie.ai/docs/zh/start 。

只绑定本机回环，只启 API 服务；用可信隧道远程测试，不开公网管理页。种子只初始化新数据卷，复用已有数据卷必须重新确认隐私开关；不要在测试供应商设置中打开“请求不脱敏”，不要配置原文备用路由。开启后也只对实际经过 Magpie 且处于其保护范围内的文本生效；图片和附件数据不会自动处理，因此这不是阻止非文本外发的强制隔离网关。不要把它作为已经通过多租户隔离验收的公共入口。

试点验收：以合成内容分别验证请求内容、工具、流式、无脱敏回退和日志/记录访问；看 3 核 4 GB 机器上的总内存、CPU、长上下文与流式并发。384 MiB/单核是试点上限而非测量结果，不要以此承诺生产容量。停止或移除 magpie-privacy 服务即可撤回试点，不需要清除 Sub2API 数据或切换旧入口。

## 本地冒烟测试

`python3 deploy/magpie-privacy/smoke.py /path/to/official/magpie` 使用临时配置及仅监听回环的模拟上游；不需要模型账号、生产数据库或 Docker。它校验 Chat Completions 的普通 JSON 和 SSE、Responses 及 Messages 转到 Chat 模拟上游的脱敏与回显还原、工具结果内容和调用 ID、密钥拦截时零转发。不等同于原生 Responses / Messages 上游、Codex WebSocket 或真实 Sub2API 的联调。

规则存在刻意保留的值。例如默认不会替换 example.com 这类示例邮箱域名；如有必须保护的组织内部格式，需单独配置并验证。冒烟测试的样例仅发给本地模拟服务。

## 上线前验收与回滚

1. 先在隔离环境运行上述冒烟测试，再用 Compose 的 `config --quiet` 验证模板；使用与目标服务器相同的平台、Sub2API 版本和数据库部署方式。单独准备测试密钥与模型权限。
2. 单独验证实际采用的入口：Codex Responses 的长上下文、多轮工具与流式读完；Claude Messages 的 tool_use/tool_result 与流式读完。若客户端使用 WebSocket 或附件，不当作这轮已保护。首轮只允许自己的测试客户端接入，且不得配置自动回退到旧入口。
3. 用合成样本分别检查 Magpie 出站、Sub2API 入站及两端错误日志的敏感原文。验证警告模式、脱敏异常和人工拦截的区别；有任何漏发或原文留存，就停止试点。只保留必要的诊断元数据，限制持久卷、日志和管理入口权限。
4. 对比启动前后的可用内存、交换空间和 CPU，再按实际长请求与并发逐级加压。记录首包时间、成功率、容器重启或 OOM、峰值内存，任何异常先回滚，不把试点上限当生产承诺。
5. 回滚时，先停止测试客户端，再执行 `docker compose -f docker-compose.yml -f docker-compose.magpie-privacy.yml stop magpie-privacy`。确认原 Sub2API 入口和健康检查不变，且隐私客户端没有自动退回未脱敏入口。不要使用 `down -v`，以免删除原数据库卷。
