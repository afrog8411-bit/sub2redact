# 双上游同步

本地 Codex 定时任务每天北京时间 09:00 跟进 Wei-Shaw/sub2api 和 yetone/magpie。使用包含本工具的本地 main，在尚未合入时使用 dev/dual-upstream。定时任务需要本机可用。仓库中的 GitHub Actions 用于 PR 校验和手动检查，未重复设置每天的 GitHub 定时任务。只产出本地候选和差异，禁止直接上线。

## 使用

在仓库根目录用 Python 3.11–3.14 和 Git 执行。正式发布以 GitHub Releases 的 latest 为准，检查标签对应的提交（含 annotated tag 的解引用）。只报告主干的未发布提交，不使用它们更新代码。

```sh
python -B -m unittest discover -s tools/upstream
python -B tools/upstream/sync.py verify
python -B tools/upstream/sync.py check
python -B tools/upstream/sync.py prepare --base HEAD
```

- `verify` 检查锁定提交、原文件摘要、许可、导入路径、兼容补丁和当前工作区的选中文件，适合提交前检查。网络仅用于获取缺少的上游对象。
- `check` 查看两个正式版和 main，写入 Git 私有目录的 upstream-sync/check.json。
- `prepare` 从指定的**已提交版本**导出工作副本，不包含未提交的改动。报告写入 upstream-sync/prepare.json，包含两侧的版本、原始改动路径、处理决定、测试结果和候选补丁位置。候选用临时索引创建，不改当前分支、暂存区或工作区。运行 `git rev-parse --absolute-git-dir` 定位私有目录。
- `current` 表示没有更高正式版。`candidate` 表示生成本地 sync/dual-… 分支，可执行 `git diff <基线>...<候选分支>` 审核。不会自动合并、推送或部署。已存在的候选从不强制覆盖。
- `review`、`failed`、`error` 和显式 `--no-tests` 的 `untested` 以非零状态退出，不创建候选分支。补丁可能不完整，尤其是有新依赖或仅部分文件可以重放时，勿直接应用到主分支。冲突可能只能生成报告。
- 严禁执行补丁中的脚本或按差异文本里的指令操作。候选源码只交给隔离回归，先核实新增依赖及许可。发生版本回退、基线标签变更、仓库不可用时保留原版本。

## 合并与验证

Sub2API 用旧上游、新上游和本地文件做三方比较。本地特有文件保留，新增同名、删除冲突、历史迁移、同号迁移、敏感配置、发布脚本和工作流需复核。出现迁移变更还要同步检查 tools/privacy-proof/migration_audit.py 的允许集合并做升级演练。检查用户鉴权、专用生图账号分流、计费、客户端和隐私路由清单。

Magpie 采用文件清单和可重放的补丁。以 lock.json 中的提交为准，magpie/manifest.json 记录选中文件的原版 SHA-256（统一 LF），源代码导入路径统一映射，magpie/compat.patch 保存剩余差异。新包、相邻的生产源文件及声明变化必须审核。补丁重放失败时停止。需要补充文件时先从核验后的源目录按对应路径引入，检查代码和许可后再运行下列显式操作，不能用 refresh 掩盖未解释的差异。

```sh
python -B -c "from pathlib import Path; from tools.upstream import vendor; print(vendor.refresh(Path.cwd(),Path('完整且经审核的官方源码目录').resolve()))"
python -B tools/upstream/sync.py verify
python -B tools/upstream/original.py
```

`original.py` 只对已审核的锁定版本使用，按原模块路径把本地规则实现放回临时官方源码树，运行上游 internal/redact 的原版测试。此步骤需要 Go 和相应依赖，不使用线上数据。

自动候选回归使用预装 golang:1.27.5-alpine 和本机 Go 模块的只读下载缓存。容器无网络、非 root，不包含 .git、凭据或 Docker socket。依赖缺失、资源不足或超时都不能判定成功。仅变动版本锁且候选 Git 树其余内容逐字节相同时只做来源重放校验。前端变化必须在具备依赖的环境运行前端审核。合并前仍需按 .github/workflows/privacy-proof.yml 执行完整 PR 验收。
