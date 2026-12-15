# Linux 图片 OCR 安装与验收

下文介绍默认的 Tesseract 引擎。RC17 可另选 [PP-OCRv6](rc17.md)，使用前请分别实测。

## 使用方式和边界

在隐私中心为指定 API Key 打开「图片 OCR」。旧 Key 与新建 Key 默认关闭，和文本标准、增强模式独立。启用后，Chat、Responses、Messages、Gemini 的原生内联图片以及图片编辑接口的上传图像在网关本机识别。通用文件附件（包括 PDF、文本文件和以文件字段传入的图片）、人脸和文件元数据不在保护范围。没有命中时原图可能完整转发。图片的旋转、背景、字号、格式以及识别误差都会影响效果。只处理发往供应商的受支持图片，不对供应商生成的图片做 OCR。

基于 [Magpie v0.1.6462](https://github.com/yetone/magpie/tree/v0.1.6462/internal/imgmask) 的 Linux Tesseract 读取、定位、绘制代码和占位符，遵循[原版 MIT 许可](../../backend/internal/privacy/magpie/LICENSE)。识别结果交给网关当前请求的文本检测和密钥隔离逻辑，遇到受限凭据拒绝转发。同一请求内复用重复图片的处理结果。RC16 对同一用户、Key、协议及策略版本下同时到达的完全相同图片共享一次识别，每个请求仍独立扫描和还原。最后一个请求结束后不保留共享结果。详见[并发对照](ocr-performance.md)及[可选轻量语言包](ocr-light.md)。没有引入独立 PP-OCR 模型或调用外部图像服务。

- 每个网关进程最多同时运行 10 个任务，每个 Tesseract 进程限制 1 个 OpenMP 线程，命令超时 20 秒。同一条消息中的多张图片顺序处理。总计最多 33,554,432 像素，单图最多 16,777,216 像素，边长不超过 16,384，文件不超过 16 MiB。并发和像素任一预算用尽即返回 503，不将未检查图片发往供应商。
- 只处理支持的静态图像。开启后不取回远程图片。读取失败、引擎缺失或不支持的图片返回 422。文本请求继续工作。OCR 可能漏检，不能保证完全遮挡。关闭开关后恢复默认转发规则。
- [RC15 历史隔离测量](rc15-ocr.json)使用同一张 [1920×1080 合成截图](ocr-synthetic.png) 分 10 个独立的 HTTP 请求发出。网关和子进程 RSS 相加的采样峰值约 1173 MiB，可能重复计算共享内存，不含数据库和 Redis。单张耗时 1.88–2.47 秒。普通文本请求中位耗时由 5.09 毫秒升至 19.88 毫秒。回环模拟上游收到的图像已改变，再次 OCR 未读出测试邮箱。此样本无法衡量普遍识别准确率或预测实际服务器性能。
- 在[隔离演练环境](handoff.md)安装双语言 Tesseract 后，从仓库根目录运行 `python3 -B tools/privacy-proof/ocr_smoke.py Linux程序 tools/privacy-proof/ocr-synthetic.png`。请勿使用真实截图或生产凭据。默认用边缘像素不同的图像测试 10 路容量。加上 `--duplicate` 可测试同图识别复用。测试执行时会创建临时数据库和 Redis 服务。

## 依赖

仓库根目录的 Dockerfile 和 `deploy/docker-compose.sub2redact.yml` 默认在运行镜像安装 Tesseract。Alpine 3.21 x86_64 的 `community` 仓库中，本次核验的三个包均为 `5.5.0-r0`。构建使用对应 Alpine 分支的仓库版本，允许补丁更新。

在原生 Alpine 3.21 上，启用同版本的 `main` 和 `community` 仓库后执行以下命令。使用容器时无需在宿主机安装。

```sh
apk add --no-cache tesseract-ocr tesseract-ocr-data-eng tesseract-ocr-data-chi_sim
tesseract --version
tesseract --list-langs
```

## 构建和检查

在仓库根目录执行。以下命令只构建镜像、检查语言，不启动网关。

```sh
docker build -t sub2redact:ocr-check .
docker run --rm --network none --user 1000:1000 --entrypoint tesseract sub2redact:ocr-check --list-langs
```

输出应各有一行 `eng` 和 `chi_sim`。默认构建缺任一语言会失败。网关通过 `tesseract --list-langs` 自动检测，调用 OCR 子进程时设置 `OMP_THREAD_LIMIT=1`，每个网关进程最多同时运行 10 个 OCR 任务。无需新增运行时环境变量。语言列表检查只验证安装，识别效果需另用中英文样图验收。

## 离线运行层

BuildKit 命名上下文 `runtime-apk` 指向本地镜像根目录。按目标 Alpine 版本和架构准备 `main/x86_64/` 与 `community/x86_64/`（其他架构替换目录名）。两者均须包含原始签名的 `APKINDEX.tar.gz` 和索引对应的所需 APK，包括全部传递依赖。保留发行版信任密钥。运行层使用 `--no-network`，前后端构建和基础镜像仍需另行准备缓存。

```sh
docker buildx build --load --build-context runtime-apk=/path/to/alpine/v3.21 -t sub2redact:ocr-check .
```

旧离线包只有 `main` 时，可显式构建无图片 OCR 的兼容镜像。此镜像无法识别图片中的敏感文字，不能用于需要图片 OCR 的部署。默认构建不会自动回退。

```sh
docker buildx build --load --build-context runtime-apk=/path/to/legacy/v3.21 --build-arg INSTALL_OCR=false -t sub2redact:no-ocr .
```
