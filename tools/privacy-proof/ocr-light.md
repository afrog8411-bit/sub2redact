# 可选的轻量中英文 OCR

适用于已按[安装说明](ocr-install.md)构建、包含 Tesseract 的 Alpine 3.21 网关。仅替换运行时实际加载的两个语言文件，保留镜像中的配置和其他语言。镜像体积不变。每个 Key 的「图片 OCR」开关仍需单独开启。不同模型可能漏掉不同文字，切换前请用业务代表性合成样本复核。

## 准备模型

在 Ubuntu 24.04（启用 universe）用普通用户执行。以下命令在仓库外新建独立目录，不安装系统软件，也不覆盖原文件。离线时可将同版本的两个 deb 放入新建目录，跳过 apt-get download。

```sh
(
  set -eu
  work=$(mktemp -d "$HOME/sub2redact-ocr.XXXXXXXX")
  cd "$work"
  apt-get download tesseract-ocr-eng=1:4.1.0-2 tesseract-ocr-chi-sim=1:4.1.0-2
  for pkg in ./*.deb; do dpkg-deb -x "$pkg" .; done
  printf 'OCR_LIGHT_DIR=%s/usr/share/tesseract-ocr/5/tessdata\n' "$work"
)
```

将输出的 `OCR_LIGHT_DIR=...` 加入原有部署环境，使用 Docker 主机上的持久绝对路径。若已设置该变量，先核对旧值。以下命令要求变量已导出，在仓库根目录使用原部署的项目名和环境执行。已有其他覆盖文件时保留原顺序，将轻量配置放最后。

```sh
set -eu
(
  cd "${OCR_LIGHT_DIR:?export OCR_LIGHT_DIR first}"
  sha256sum -c - <<'CHECK'
7d4322bd2a7749724879683fc3912cb542f19906c83bcc1a52132556427170b2  eng.traineddata
a5fcb6f0db1e1d6d8522f39db4e848f05984669172e584e8d76b6b3141e1f730  chi_sim.traineddata
CHECK
)
ocr_compose() {
  docker compose -f deploy/docker-compose.yml -f deploy/docker-compose.sub2redact.yml \
    -f deploy/docker-compose.ocr-light.yml "$@"
}
ocr_compose config -q
ocr_compose run --rm --no-deps --user 1000:1000 --entrypoint sh sub2api -ec '
  tesseract --list-langs
  sha256sum /usr/share/tessdata/eng.traineddata /usr/share/tessdata/chi_sim.traineddata
  grep /usr/share/tessdata/ /proc/mounts
'
ocr_compose run -T --rm --no-deps --user 1000:1000 --entrypoint tesseract \
  sub2api stdin stdout -l eng+chi_sim tsv < tools/privacy-proof/ocr-synthetic.png
```

宿主机两项校验应均通过，容器内摘要应逐项一致，两个挂载应显示 `ro`，识别输出应含 `Workspace` 和文字坐标。缺少源文件时 Compose 不会自动创建目录。先完成上述验证，避免直接对在线服务试错。

## 启用和回退

在允许短暂中断的窗口，沿用上述函数执行 `ocr_compose up -d --no-deps --no-build --force-recreate sub2api`。后续部署也需保留此覆盖文件和环境变量。回退时从原命令中去掉 `-f deploy/docker-compose.ocr-light.yml`，使用同样参数重建网关容器，即可重新使用镜像自带语言包。无需删除模型或重建数据库。
