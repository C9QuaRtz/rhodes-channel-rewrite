# Changelog

本文件记录用户可见的显著变更，格式参考
[Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)。Git 标签与 Release
版本号统一使用小写 `v` 前缀，例如 `v1.1.3`。

## 升级与迁移

### 从 v1.1.2 升级到 v1.1.3

- **Linux 透明代理支持网卡多选**：省略 `--iface` 时先列出可自动扫描的以太网接口并要求
  终端多选（不会自动全选）；`--iface` 现可传入逗号或空白分隔的多张网卡，例如
  `--iface eth0,wlan0`。
- **多网卡分别扫描与接管**：省略 `--phone-ip` 时逐张扫描所选网卡 IPv4 子网、合并列出
  带网卡名的目标设备并要求多选；每张网卡只对分配给自己的目标生效，分别生成 nft/iptables
  规则、调整 `send_redirects` 并发送 ARP 回复。
- **多网卡参数限制**：`--gateway` 仅适用于单选一张网卡，多网卡时按各网卡默认路由推断或
  逐张提示输入；多张网卡时 `--addr` 只能绑定 `0.0.0.0`。
- **回滚状态升级为 v3**：按网卡记录网关、目标、防火墙规则与原 `send_redirects`；v1.1.3
  仍可读取并清理 v1.1.0 的 v1 状态与 v1.1.1/v1.1.2 的 v2 状态。

### 从 v1.1.1 升级到 v1.1.2

- **Release 资产改名并包含架构与版本**：发布压缩包从固定文件名改为
  `<组件>-<架构>-<version>.zip`，`<version>` 必须带小写 `v` 前缀。当前资产为：
  - `windows-proxy-amd64-<version>.zip`
  - `ios-proxy-on-windows-amd64-<version>.zip`
  - `ios-proxy-on-linux-amd64-<version>.zip`
  - `android-proxy-app-arm64-<version>.zip`
- **压缩包运行目录统一为 `runtime/`**：可执行文件、APK、启动与辅助脚本、模块 README 不再
  位于与压缩包同名的目录。解压后请把启动命令、快捷方式与自动化脚本中的旧路径改为
  `runtime/...`（例如 `python runtime\start.py`、`./runtime/start.sh`、
  `runtime\RhodesProxy.apk`）。
- **配置与公共文档位置**：`rhodes-posts.json` 仍放在解压目录根层；`post-builder.html`、
  `docs/posts-config.md`、`docs/troubleshooting.md`、`LICENSE` 与
  `THIRD_PARTY_NOTICES.md` 位于包根或包根 `docs/` 下。
- **源码仓库路径不变**：源码仓库仍使用 `windows-proxy/`、`ios-proxy-on-windows/`、
  `ios-proxy-on-linux/` 与 `android-proxy-app/`；只有 Release 压缩包内统一为 `runtime/`。

## [v1.1.3] - 2026-12-27

### Added

- Linux 透明代理在省略 `--iface` 时列出可自动扫描的以太网接口并要求终端多选（支持
  `1,3`、`1-3` 等输入形式，不会自动全选）；`--iface` 支持逗号或空白分隔的多张网卡。
- 多网卡模式按网卡分别扫描 IPv4 子网、合并列出带网卡名的设备并多选目标；每张网卡独立
  生成 scoped nft/iptables 规则、应用并恢复各自的 `send_redirects` 与单播 ARP 回复。
- Linux 回滚状态升级为 v3（按网卡记录），继续兼容读取与清理 v1/v2 状态文件。

### Changed

- 不带参数运行 `ios-proxy-on-linux/start.sh` 不再报 `-iface is required`，而是进入
  “先多选网卡、再扫描并多选目标设备/IP”的完整交互流程。
- 多网卡时逐张推断或提示默认网关，`--gateway` 仅允许单选一张网卡；`--addr` 在多网卡
  场景只能绑定 `0.0.0.0`。
- 根 README、Linux/Windows 模块 README、排障文档与 `start.sh` 帮助同步多网卡多选行为与
  限制说明。

### Fixed

- 修复省略 `--iface` 时直接失败，以及多网卡场景仍按单网卡生成规则、sysctl 与回滚状态的
  问题。

## [v1.1.2] - 2026-12-27

### Added

- 新增 `CHANGELOG.md`、`CONTRIBUTING.md`、`docs/troubleshooting.md`、环境与支持矩阵，以及
  GitHub Issue/PR 模板。
- Release 压缩包随附 `docs/troubleshooting.md`。
- 新增 Markdown 相对链接检查测试 `scripts/test_docs_links.py`。

### Changed

- Release 压缩包统一命名为 `<组件>-<架构>-<version>.zip`，版本号必须带小写 `v` 前缀。
- `scripts/package_release.py` 新增必填参数 `--release-version`，缺少 `v` 前缀时拒绝打包。
- 压缩包内脚本、可执行文件、APK 与模块 README 统一移至 `runtime/`，不再使用与压缩包同名的
  目录。
- Windows 启动器提示、CI/Release 工作流与各模块文档同步更新至新路径和新命名。

### Fixed

- 修复 `ios-proxy-on-windows/README.md` 在单模块 Release 包中指向另一模块源码目录的失效
  相对链接。

## [v1.1.1] - 2026-12-27

### Added

- Linux 透明代理支持接口 IPv4 子网扫描与终端交互式多选；多目标回滚状态升级为 v2，并兼容
  v1 状态文件。

### Changed

- 项目名称更新为“罗德岛动态频道 - 贴文本地改写工具”。
- `android-app/` 重命名为 `android-proxy-app/`；iOS Windows 发布压缩包改名为
  `ios-proxy-on-windows.zip`。
- 文档移除不必要的 `--config rhodes-posts.json` 参数示例。

## [v1.1.0] - 2026-12-27

### Added

- 新增 `ios-proxy-on-linux/` 透明 ARP + nftables + TLS 实现及 Linux Release 压缩包。
- 抽取共享 `shared/go/iosproxy/` 供 Windows 与 Linux 两种 iOS 实现复用。

### Changed

- `ios-cve-proxy/` 重命名为 `ios-proxy-on-windows/`。
- Linux 透明代理通过必填 `--phone-ip` 指定单个目标 IPv4，其它流量原样转发。

## [v1.0.0] - 2026-12-27

### Added

- 初始公开版本：Windows 本地代理、Android 代理与应用、Windows 端 iOS 手动代理、共享配置
  改写核心、单页配置构建器和便携 Release 压缩包。
