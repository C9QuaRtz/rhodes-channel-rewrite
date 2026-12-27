# 故障排查与退出核验

本文档适用于源码仓库与 Release 压缩包。Release 解压后的实际运行文件统一位于
`runtime/`，`rhodes-posts.json` 放在解压目录根层。

> **排查前先脱敏。** 不要在公开 Issue、截图或日志中提供真实 IP/MAC、设备序列号、
> CA 私钥或证书、`rhodes-posts.json`、完整代理日志、token、Cookie 或账号信息。示例统一
> 使用占位符或 RFC 5737 文档地址（`198.51.100.0/24`、`203.0.113.0/24`）。
> 安全漏洞请按 `SECURITY.md` 走私密报告渠道，不要创建公开 Issue。

## 通用检查

1. **确认版本与包名**：Release 资产名称应为 `<组件>-<架构>-<version>.zip`，其中
   `<version>` 必须带小写 `v` 前缀。解压后应能看到 `runtime/`、`post-builder.html`、
   `docs/posts-config.md`、`docs/troubleshooting.md`、`LICENSE` 与
   `THIRD_PARTY_NOTICES.md`。
2. **校验压缩包**：`SHA256SUMS` 与压缩包一起从 Release 下载，不在压缩包内部。Linux 可在
   压缩包所在目录运行 `sha256sum -c --ignore-missing SHA256SUMS`；Windows 可用
   `Get-FileHash -Algorithm SHA256` 计算下载文件的哈希后与 `SHA256SUMS` 中对应行比较。
3. **校验配置**：确认 `rhodes-posts.json` 位于解压目录根层，或通过 `--config` 传入绝对
   路径。可用以下只读命令校验：
   - Windows 本地代理：`runtime\windows-proxy.exe -validate-config rhodes-posts.json`
   - iOS Windows 手动代理：`runtime\rhodes-ios-proxy.exe -validate-config rhodes-posts.json`
   - iOS Linux 透明代理：`./runtime/start.sh --validate-config rhodes-posts.json`
   - Android：在应用内重新导入配置，导入前会先校验。
4. **升级后仍报“找不到文件”**：旧版解压路径是模块同名目录（如 `windows-proxy\...`）。
   新版 Release 统一改为 `runtime\...` / `runtime/...`；请更新快捷方式和自定义脚本，源码仓库
   目录保持不变。
5. **不要混淆源码构建与 Release**：`--build` 只适用于源码仓库，且需要 Go 1.22+（Android
   需要 Go 1.24+）。Release 解压目录不含 Go 源码，直接使用 `runtime/` 中已打包的二进制。

## Windows 本地代理

### 启动失败或证书安装未完成

- 首次启动需要通过 UAC 将项目生成的 CA 写入 `LocalMachine\Root`；取消 UAC 会导致启动器
  退出。重新运行 `python runtime\start.py` 并允许提权。
- 若提示根证书安装失败，可在解压目录以管理员身份运行
  `powershell.exe -NoProfile -ExecutionPolicy Bypass -File runtime\install-ca.ps1`，或双击
  `runtime\install-ca.cmd`。
- 不要长期保留该根 CA。测试结束后运行 `runtime\uninstall-ca.cmd`，按提示允许 UAC；脚本会
  按证书指纹从 `LocalMachine\Root` 与 `CurrentUser\Root` 移除，而不是批量删除同名证书。

### PAC 未生效或游戏未走代理

- 完全退出并重新打开 Windows 版游戏；仅刷新页面通常不会重新读取系统 PAC。
- 确认当前用户的 `AutoConfigURL` 指向 `http://127.0.0.1:8464/proxy.pac`，且本地健康检查
  `http://127.0.0.1:8464/__rhodes/health` 可访问。
- 检查 `127.0.0.1:8464` 是否被其他程序占用；如修改了 `--listen`，确认代理实际监听端口与
  PAC 地址一致。
- 需要只验证代理本身时，可使用 `python runtime\start.py --no-set-proxy` 并手动通过
  `curl -x http://127.0.0.1:8464` 测试，确认后再恢复 PAC 流程。
- `--skip-ca-check` 仅用于测试，不代表证书已受信任；不要把它当作常规修复手段。

### 退出后 PAC 或进程残留

- 启动器异常退出后，运行 `python runtime\stop.py` 从
  `runtime\.state\proxy-backup.json` 恢复原系统代理设置并尝试结束残留的
  `windows-proxy.exe`。
- 若状态文件也不存在，请手动检查 Windows“Internet 选项”或“设置 → 网络和 Internet →
  代理”中的自动配置脚本设置，确认不再指向本地代理地址。
- 测试结束必须重新运行系统代理检查并确认 `runtime\uninstall-ca.cmd` 已移除 CA。

## iOS（Windows 手动代理）

### iPhone 无法连接或游戏没有变化

- 确认 PC 与 iPhone 在同一受控局域网，AP 未启用客户端隔离；iPhone 上的 VPN 与
  iCloud Private Relay 已关闭。
- 在管理员 PowerShell 中为手机所在网段单独放行防火墙，不要对公网或 `0.0.0.0/0` 放行：
  `pwsh -File runtime\allow-firewall.ps1 -RemoteAddress '<phone-subnet-cidr>'`。
- 确认 iPhone 的 Wi-Fi 手动代理服务器填写的是 PC 的局域网地址、端口为 `8463`、认证关闭；
  代理默认监听 `0.0.0.0:8463` 且没有客户端认证，测试后应立即关闭。
- 目标设备必须低于 iOS/iPadOS `18.7.13` 与 `27.3.1`；已修补设备不会接受该证书链，这是
  预期行为，不应尝试绕过。
- 若仅在本机验证，可使用 `--host 127.0.0.1`，此时手机无法接入属于预期。

### 后台启动或停止异常

- 检查 `runtime\proxy.log` 与 `runtime\proxy.log.err` 中的脱敏错误信息；不要公开包含真实
  网络信息或完整请求内容的日志。
- 后台运行由 `pwsh -File runtime\run.ps1` 启动，`pwsh -File runtime\stop.ps1` 停止并读取
  `runtime\proxy.pid`。
- 放行脚本创建的防火墙规则名为 `Rhodes iOS Proxy 8463`；测试结束后如不再需要，可在管理员
  PowerShell 中检查并移除该规则：
  `Get-NetFirewallRule -DisplayName 'Rhodes iOS Proxy 8463' | Remove-NetFirewallRule`。
- 最后把 iPhone Wi-Fi 的“配置代理”改回“关闭”。

## Android 应用与代理

### 无法开启代理或 Root 不可用

- 确认设备为 Android 8.0（API 26）及以上、`arm64-v8a`，并已通过 KernelSU 或 Magisk 获取
  Root、在 Root 管理器中授权给 `com.rhodes.proxy`。其他架构或未 Root 设备不受支持。
- 若 Root 授权弹窗未出现，检查 Root 管理器的授权列表与“超级用户”开关；不要在未确认来源
  的设备上关闭系统安全机制。
- 若提示配置非法，请用 `post-builder.html` 重新导出并导入 `rhodes-posts.json`；应用不会在
  启动时静默覆盖非法配置。

### 开启后没有生效或需要清理

- 确认游戏已完全重启，代理只通过 hosts bind mount 处理目标域名，不影响其他域名。
- 点击应用内「关闭代理」。正常情况下会停止代理进程、卸载 hosts 挂载、移除本次会话 CA 并
  清理 `http_proxy` 覆盖；重启设备也会自动恢复。
- 若系统更新、异常退出或清理中断，先重启设备以恢复系统挂载与临时 CA；重启后打开应用确认
  代理已关闭，并再次点击「关闭代理」以清理残留进程或全局代理覆盖。
- 安装 APK 报签名不一致（例如先装调试包再装 Release 包）时，需要使用签名一致的安装包；
  卸载旧包会清除应用私有数据，卸载前请先备份自己的配置。

## iOS（Linux 透明代理）

### 权限、依赖与目标选择失败

- 需要 root（或 `CAP_NET_ADMIN` + `CAP_NET_RAW`）、`nft` 与 `bash`，并位于与测试设备相同的
  二层 IPv4 网段；只可在本人拥有或获授权的设备与隔离 AP/VLAN 上运行。
- 不传 `--iface` 时会先列出可自动扫描的以太网接口并要求终端多选（不会自动全选）。如果
  列表里没有目标网卡，检查该接口是否已启用、非回环、带 6 字节 MAC、恰好只有一个 IPv4
  地址且掩码长度在 `/23`～`/30`；不满足时显式传入 `--iface` 与 `--phone-ip`（例如
  `--iface eth0 --phone-ip 198.51.100.10`），显式模式不做自动扫描。
- 省略 `--phone-ip` 时，程序会逐张扫描所选网卡的 IPv4 子网，再合并列出设备并要求终端
  多选目标；未选中任何设备的网卡会被跳过。若提示目标不在任何所选网卡子网内，或某张
  显式选择的网卡没有分配目标，请核对 `--phone-ip` 与 `--iface` 对应关系；同一目标 IP
  不能同时分配给多张网卡。
- 多张网卡时不能传 `--gateway`，否则会报错；请省略该参数，由程序按各网卡默认路由推断，
  缺失时逐张提示输入。多张网卡时 `--addr` 只能为 `0.0.0.0:<port>`，指定单张网卡 IPv4
  会被拒绝。
- AP/交换机启用客户端隔离、ARP 检查或端口安全时，可能看不到设备或无法重定向；这不是脚本
  能自动修复的问题，请调整隔离实验网络。
- 先运行 `--dry-run` 检查解析计划与规则；`--dry-run` 不修改系统状态，也不会在非 root 时
  执行 `nft -c` 语法检查，但为了解析计划仍会要求完成网卡/目标选择（省略参数时）。
- 目标设备始终不可用时，检查实验 AP 是否关闭 IPv6，或目标域名是否返回 AAAA；当前实现只
  覆盖 IPv4 ARP、TCP/443 与 UDP/443 的 QUIC 回退，不处理 IPv6/NDP。

### 异常中断后的恢复与核验

正常前台退出按 `Ctrl+C`，程序会恢复所有已选网卡上目标的 ARP、独立 nft 表、临时
iptables 规则，以及全局和每张所选网卡的 IPv4 sysctl。若进程被强杀或终端异常断开，在
解压目录运行：

```bash
./runtime/start.sh --cleanup
```

从源码仓库运行时改用 `./ios-proxy-on-linux/start.sh --cleanup`；非 root 会自动 sudo。清理后
核验以下项目：

```bash
sudo nft list table ip rhodes_arp          # 应提示表不存在
sudo iptables -S | grep rhodes_arp_proxy   # 应无输出
ls -l /run/rhodes-arp-proxy/state.json     # 应提示文件不存在
sysctl net.ipv4.ip_forward net.ipv4.conf.all.send_redirects
```

`sysctl` 应恢复到运行前记录的值，而不是假设固定为某个值；还应核对每张曾使用的网卡
`sysctl net.ipv4.conf.<iface>.send_redirects`。不要手工清空整个 nft ruleset 或重启无关
网络服务；若清理步骤失败，状态文件会保留，可排查网卡状态后再次执行 `--cleanup`。退出后
目标设备短暂无法联网可能来自设备或 AP 缓存的旧 ARP 表项，等待老化或让设备重新连接实验
Wi-Fi 后再验证。

## 打包、发布与问题反馈

- 直接运行 `scripts/package_release.py` 时必须传入 `--release-version vX.Y.Z`；缺少小写
  `v` 前缀会以退出码 `2` 拒绝打包。生成的文件名应包含组件、架构和版本，例如
  `windows-proxy-amd64-v1.1.3.zip`。
- 如发现压缩包内没有 `runtime/` 或仍出现与压缩包同名的目录，请核对使用的发布版本与校验
  和；不要手工移动脚本临时绕过，优先报告发布资产问题。
- 提交 Issue 前请提供：受影响组件、Release 版本或 commit、操作系统/设备版本与架构、最小
  复现步骤、预期与实际行为，以及**已脱敏**的最小错误信息。不要附带真实地址、设备标识、
  证书、私钥、个人配置或完整日志。
