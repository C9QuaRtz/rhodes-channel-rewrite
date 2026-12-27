# 参与贡献

感谢愿意改进本项目。提交前请先阅读 [README.md](README.md)、[SECURITY.md](SECURITY.md)、
[docs/troubleshooting.md](docs/troubleshooting.md) 与相关模块文档。

## 合规与安全红线

- 仅面向本人拥有或获明确授权的设备、账号与受控网络；不要提交绕过授权、扩大攻击面或默认
  接管整个网段的改动。
- 不要在仓库、Issue、PR 或讨论中粘贴真实 IP/MAC、设备序列号、证书/私钥、
  `rhodes-posts.json`、完整代理日志、token、Cookie 或任何凭据。
- 安全漏洞不要公开提交；请按 [SECURITY.md](SECURITY.md) 使用仓库的私密漏洞报告渠道。
- 不提交官方页面、脚本、图片、表情素材、feed 或任何无许可证的第三方参考实现。
- 不要引入不必要的第三方依赖或外部 CDN 资源；本项目坚持 Go 标准库、用户脚本仅使用
  Python 标准库，以及不依赖网络的离线单文件构建器。

## 开发环境

- **Go**：1.22+；`android-proxy/` 与 APK 构建需要 Go 1.24+。
- **Android 构建**：JDK 17+、Android SDK（build-tools 与一个平台 `android.jar`）。
- **脚本与测试**：Python 3.10+（CI 使用 3.12，仅标准库）；修改 Linux 脚本时建议使用
  `bash -n` 做语法检查。
- **平台要求**：Windows 相关脚本在 Windows 10/11 + PowerShell 上验证；Linux 透明代理的
  真实网络测试只能在本人控制的隔离 AP/VLAN 上进行。

## 本地检查

在仓库根目录至少运行：

```bash
for module in shared/go/postsrewrite shared/go/iosproxy ios-proxy-on-linux windows-proxy android-proxy ios-proxy-on-windows; do
  (cd "$module" && go test ./... -count=1 && go vet ./...)
done
python3 -m unittest discover -s post-builder -p "test_*.py" -v
python3 -m unittest discover -s scripts -p "test_*.py" -v
python3 scripts/check_public_tree.py
```

Windows PowerShell 下的等价模块循环见 [README.md](README.md) 的“构建、测试与发布”一节；
请将 `python3` 替换为 `python`。涉及打包逻辑时，还需确认生成的压缩包名称带小写 `v` 前缀、
架构正确，且包内实际运行文件位于 `runtime/`。

## 代码约定

- **Go**：使用 `gofmt`；平台相关逻辑通过 `//go:build` 隔离；三端共用的改写、配置校验与
  iOS 协议逻辑应优先放在 `shared/go/`，不要把 Windows/Linux 专用代码混入共享实现。
- **Python**：用户启动器保持标准库实现与 Python 3.10+ 兼容；使用 `pathlib` 和相对脚本位置
  解析路径，确保同一启动器在源码模块目录与 Release 的 `runtime/` 目录下都能工作。
- **Shell / PowerShell**：谨慎引用路径并做好失败处理；修改以 root 运行的脚本时，应校验输入、
  目标目录与权限，避免执行或清理不受信任的路径。
- **配置构建器**：修改 `template.html`、`app.js` 或 `emojis.json` 后运行
  `python post-builder/build.py` 重新生成 `post-builder/post-builder.html`。
- **文档**：同步更新根 README、相关模块 README 与本文件所在仓库的
  [CHANGELOG.md](CHANGELOG.md)；相对链接必须指向真实文件，并会由
  `scripts/test_docs_links.py` 检查。

## 测试与发布约定

- 修复缺陷时尽量补充回归测试；协议与改写逻辑优先复用 `shared/contract/fixtures` 与本地
  loopback/`httptest`，不要在测试中访问真实局域网或外部网络。
- 新增根目录文件时，需要同步更新 `.gitignore` 与 `scripts/check_public_tree.py` 的公开树
  白名单，并补充对应测试。
- Release 版本号必须使用小写 `v` 前缀；压缩包命名为
  `<组件>-<架构>-<version>.zip`；实际运行文件统一放在 `runtime/`；公共配置/排障文档放在
  `docs/`。修改这些约定时需同步更新打包脚本、测试、工作流与全部相关文档。
- 提交 Issue 或 PR 前请先运行 [docs/troubleshooting.md](docs/troubleshooting.md) 中的最小
  核验，并移除所有真实网络信息、设备标识、证书、配置与日志。

## Pull Request

- 保持变更聚焦，说明行为变化、风险、验证方式与关联 Issue。
- 使用仓库的 Pull Request 模板逐项确认；请勿在截图或日志中保留敏感信息。
- 贡献代码默认按本仓库的 MIT License 授权。
