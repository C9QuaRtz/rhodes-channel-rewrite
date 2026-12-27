# 罗德岛动态频道 - 贴文本地改写工具

一个只在本机与受控局域网运行的页面与配置改写工具集，包含 Windows、Android 与 iOS
三端实现（其中 iOS 提供 Windows 手动代理与 Linux 透明代理两种接入方式）、共享 Go 核心、
单文件配置构建器和完整文档。

## 重要声明

> **协议与使用风险声明**
>
> 本项目的行为与意图已直接或间接违反了《[鹰角网络游戏使用许可及服务协议](https://user.hypergryph.com/protocol/ak/service)》，部署并运行本项目即视为你已明确理解相关风险，并愿意自行承担违反相应条例所可能带来的后果。您因实际使用此项目而被采取的任何官方处罚措施（包括但不限于限制游戏功能使用、账号冻结、账号封禁等）均与本项目及其作者无关。
>
> （虽然本项目基本是agent写的，但这一点还是由我亲自明确声明。请重视。你的干员还在等你回来。）

> **非官方项目声明**
>
> 本项目与 Hypergryph、Yostar、《明日方舟》或其关联方无任何隶属或授权关系。
> 项目名称仅用于说明兼容目标；相关商标、游戏客户端、页面、图片、文案与其他游戏资源
> 均归其权利人所有。本仓库不包含、不提供任何官方游戏素材或第三方参考实现代码。
>
> 请只在自己拥有或已获明确授权的设备、账号和网络上使用，并遵守适用法律、服务条款与
> 平台规则。iOS 模块属于双用途安全研究代码，包含实际 MitM 行为，详见
> [`SECURITY.md`](SECURITY.md)。

## 安全风险

部署和运行本项目会主动改变设备的证书信任与网络边界。使用前请确认你已经理解以下风险：

- **本地根证书会扩大 TLS 信任面。** Windows 端会将项目生成的本地 CA 写入系统受信任根存储，
  其证书和私钥（`ca.crt`、`ca.key` 等）保存在 `%LOCALAPPDATA%\rhodes-webview\certs`；
  Android 端会在 Root 会话中临时安装同类本地 CA。只要该根 CA 仍被信任，任何取得其私钥
  的个人或程序都能为任意域名签发被信任该 CA 的系统或应用所接受的证书，导致相应的
  HTTPS/TLS 校验失效。请勿分享 CA 私钥或证书目录；测试结束后必须移除本地根 CA
  （Windows 在 Release 解压目录运行 `runtime\uninstall-ca.cmd`，源码仓库中为
  `windows-proxy\uninstall-ca.cmd`；Android 在应用内关闭代理并确认完成清理）。
  
- **Android Root 会削弱设备隔离。** 应用需要 KernelSU 或 Magisk 的超级用户权限，并执行
  hosts bind mount 与临时系统 CA 安装。Root 环境下的恶意应用或被入侵的进程可能读取代理
  私钥、篡改配置与脚本，或干扰挂载和代理行为。请只在可信、可接受相应风险的设备上使用。
  
- **iOS 模块属于 MitM 研究代码，会改变网络入口。** Windows 实现作为 iPhone 手动 HTTP
  代理默认监听 `0.0.0.0:8463` 且没有客户端认证，同一网络中的设备可能借道；Linux 实现需要
  root，会临时修改所选目标设备的 ARP 映射、添加独立 nftables 表与按目标限定的 iptables
  规则，并调整 IPv4 sysctl。省略 `--iface` 时它会先列出可用网卡并要求在终端手动多选；
  省略 `--phone-ip` 时再扫描所选网卡的 IPv4 子网并要求多选目标设备，均不会自动全选；
  选中多张网卡或多台设备即对这些网卡/设备全部透明接管。请仅在本人拥有或获授权的设备与
  受控隔离局域网中使用：Windows 端用防火墙限制来源并在测试后关闭手动代理；Linux 端只
  选择自己的网卡与设备、关闭 AP 的 IPv6、按 `Ctrl+C` 安全退出，异常退出后用 `--cleanup`
  恢复；切勿暴露到公网或公共 Wi-Fi。
  
- **异常退出可能残留代理配置。** 系统 PAC（`AutoConfigURL`）、Wi-Fi 手动代理、hosts 挂载、
  临时证书，以及 Linux 的 `ip rhodes_arp` 表、iptables 规则与 sysctl/ARP 状态在崩溃、断电
  或被强制终止时可能未清理。请按各端「停止与清理」步骤检查并恢复，不要在代理仍开启时继续
  日常使用设备。
  
- **配置、日志、状态与证书可能包含敏感信息。** `rhodes-posts.json` 会内嵌你选择的头像、
  配图和文案；代理日志、Linux 回滚状态文件及本地证书也可能泄露设备或网络信息。不要将它们
  提交到公开仓库或发送给他人。

## 组件

| 目录 | 作用 |
| --- | --- |
| `shared/go/postsrewrite` | 三端共用的配置校验、feed 改写、资源路由、本地点赞态与热加载逻辑 |
| `shared/go/iosproxy` | Windows 与 Linux 两种 iOS 实现共用的证书、ClientHello/SNI 与改写服务逻辑 |
| `shared/go/postsrewrite/certgen` | 每台设备独立生成 CA 与 180 天服务器证书 |
| `windows-proxy/` | Windows 本地受信任 CA + PAC + HTTPS CONNECT 重写代理 |
| `android-proxy/` | Android 本地 HTTPS 反向代理（Go） |
| `android-proxy-app/` | 带 Root 开关、配置导入与证书初始化的 Android 应用源码 |
| `ios-proxy-on-windows/` | 面向未修补 iOS/iPadOS 的 Windows 端本地 HTTPS 研究代理（iPhone 手动 HTTP 代理） |
| `ios-proxy-on-linux/` | 面向未修补 iOS/iPadOS 的 Linux 透明 ARP + nftables + TLS 实现（Release 提供 linux/amd64 包） |
| `post-builder/` | 纯前端单文件帖子配置生成器源码与构建产物 |
| `docs/posts-config.md` | 配置格式、排序语义、富文本语法与代理行为规范 |
| `docs/troubleshooting.md` | 各端常见故障、退出核验、恢复步骤与脱敏反馈清单 |

## 环境与支持矩阵

| 组件 / 用途 | 支持环境 | 架构 | 关键前置条件 | Release 资产 |
| --- | --- | --- | --- | --- |
| Windows 本地代理 | Windows 10/11、PowerShell、Python 3.10+ | `amd64` | 允许 UAC 初始化本机 CA 与 PAC；有效 `rhodes-posts.json` | `windows-proxy-amd64-<version>.zip` |
| Android 应用与代理 | Android 8.0（API 26）及以上；KernelSU 或 Magisk 已授权 Root | `arm64-v8a` | 在 Root 管理器中授权 `com.rhodes.proxy`；有效配置 | `android-proxy-app-arm64-<version>.zip` |
| iOS 设备（两种实现共用） | 未修补的 iOS/iPadOS，低于 `18.7.13` 与 `27.3.1` | — | 仅限本人拥有或获明确授权的测试设备 | — |
| iOS（Windows 手动代理） | Windows 10/11、PowerShell、Python 3.10+ | `amd64` | 与设备同一受控局域网；iPhone 手动 HTTP 代理 `8463`；关闭 VPN 与 iCloud Private Relay | `ios-proxy-on-windows-amd64-<version>.zip` |
| iOS（Linux 透明代理） | Linux、bash、root（或 `CAP_NET_ADMIN` + `CAP_NET_RAW`）、`nft`；可选 `iptables` | `linux/amd64` 预编译；其它架构源码构建 | 与设备同一二层 IPv4 网段；实验 AP 关闭 IPv6；建议隔离 AP/VLAN | `ios-proxy-on-linux-amd64-<version>.zip` |
| 配置构建器 | 现代桌面浏览器，离线打开 | 任意 | 无 | 包根 `post-builder.html` |
| 源码构建 | Go 1.22+（Android 需 Go 1.24+）；APK 另需 JDK 17+ 与 Android SDK | 视目标平台 | 仅 `--build` 或源码构建需要；Release 已含预编译产物 | — |

补充约束：

- **Linux 网卡与自动扫描限制**：省略 `--iface` 时，程序先列出可自动扫描的以太网接口
  （每个接口只有一个 IPv4 地址且掩码长度在 `/23`～`/30`）并要求终端交互式多选；省略
  `--phone-ip` 时逐张扫描所选网卡对应子网并合并列出设备，再要求终端交互式多选目标。
  更大子网、多 IPv4 地址或非交互环境必须显式传入 `--phone-ip`（可配合 `--iface`）。
  多张网卡时 `--gateway` 不可用（按各网卡默认路由推断或逐张提示），`--addr` 只能绑定
  `0.0.0.0`。
- **Root 方案**：KernelSU 与 Magisk 均在支持范围内，但不同 ROM、Android 版本和安全补丁可能
  影响 Root、bind mount 与系统 CA 行为，本项目不声明特定的 Root 框架最低版本。
- **Python 与 Go**：Release 用户通常不需要安装 Go；Windows 本地代理与 iOS Windows 手动代理
  的启动器需要 Python 3.10+（仅标准库），Linux 预编译包与 Android APK 不需要 Python。

## 快速开始

Release 压缩包按 `<组件>-<架构>-<version>.zip` 命名，其中 `<version>` 为带小写 `v` 前缀的
发布版本（例如 `v1.1.3`），当前提供：

- `windows-proxy-amd64-<version>.zip`
- `ios-proxy-on-windows-amd64-<version>.zip`
- `ios-proxy-on-linux-amd64-<version>.zip`
- `android-proxy-app-arm64-<version>.zip`

每个压缩包的实际运行文件统一位于 `runtime/` 目录（可执行文件或 APK、启动与辅助脚本、
模块 README），包根另有 `post-builder.html`、`docs/posts-config.md`、
`docs/troubleshooting.md`、`LICENSE` 与 `THIRD_PARTY_NOTICES.md`。解压后把
`rhodes-posts.json` 放在解压目录根层，即可按对应平台指引运行。各实现使用同一份配置文件，
运行流程彼此独立。从旧版升级时，请先阅读 [`CHANGELOG.md`](CHANGELOG.md) 的“升级与迁移”。

### 准备配置（各端通用）

直接打开 `post-builder/post-builder.html`（Release 压缩包根目录中为 `post-builder.html`），
添加帖子、导入头像和配图，然后导出 `rhodes-posts.json`。修改构建器源码后可重新生成：

```powershell
python post-builder\build.py
```

`rhodes-posts.json` 会包含你选择的图片和个人内容，因此仓库默认忽略所有同名文件；
请勿将自己的配置提交到公开仓库。各实现都会在启动或导入时校验配置；运行中修改会按文件状态热加载，
重新加载失败时保留上一份有效配置。

### Windows 端

适用于在 Windows 本机运行 Windows 版游戏。

**前置条件**

- Windows 10/11 与 PowerShell。
- Python 3.10+，启动器仅使用标准库。
- 一份有效的 `rhodes-posts.json`，放在仓库根目录或 Release 解压目录。
- 首次运行需要同意管理员 UAC 提权，用于将本地 CA 写入系统受信任根存储并临时设置当前
  用户的 PAC。

**启动**

在 Release 压缩包解压目录运行（从源码仓库运行时将 `runtime` 替换为 `windows-proxy`）：

```powershell
python runtime\start.py
```

启动器默认直接运行 `runtime\windows-proxy.exe`，校验配置后在
`%LOCALAPPDATA%\rhodes-webview\certs` 生成每台设备独有的 CA 与 180 天叶证书，通过 UAC
将 CA 写入 `LocalMachine\Root`，并临时把 `ak-webview.hypergryph.com` 的 PAC 指向
`127.0.0.1:8464`。启动后请完全退出并重新打开 Windows 版游戏。

**停止与清理**

- 在运行启动器的终端按 `Ctrl+C`：停止代理并恢复原 PAC。
- 若启动器异常退出：运行 `python runtime\stop.py` 恢复 PAC。
- 测试结束后务必运行 `runtime\uninstall-ca.cmd`，按 UAC 提示移除本地根 CA；
  不要长期保留该信任。

**从源码构建（可选）**

仅在从源码仓库运行或修改代码后需要重新编译时，在仓库根目录传入 `--build`（需要 Go 1.22+）：

```powershell
python windows-proxy\start.py --build
```

完整参数与证书说明见 [`windows-proxy/README.md`](windows-proxy/README.md)。

### Android 端

适用于在已 Root 的 Android 手机上运行移动版游戏。

**前置条件**

- Android 8.0（API 26）及以上，arm64（`arm64-v8a`）手机；当前 APK 仅内置 arm64 代理。
- 设备已通过 KernelSU 或 Magisk 获取 Root；安装后必须在 Root 管理器中给本应用
  （包名 `com.rhodes.proxy`）授予超级用户权限。没有 Root 或未授权时无法启用代理。
- 一份有效的 `rhodes-posts.json`，可通过应用内「选择 / 导入配置 JSON」导入。

**安装与启动**

安装 APK（下例中 `<apk-path>` 为 `android-proxy-app-arm64-<version>.zip` 解压出的
`runtime\RhodesProxy.apk`，或本地构建产物 `android-proxy-app\build\RhodesProxy.apk`）：

```powershell
adb -s <device-serial> install -r <apk-path>
```

在手机上打开 Rhodes Proxy，依次导入 `rhodes-posts.json`、点击「开启代理」，并在
KernelSU/Magisk 弹窗中授予 Root。应用会在 Root 会话内初始化本机 CA 与叶证书、为目标
域名建立 hosts bind mount，并启动 `127.0.0.1:443` 本地代理。

**停止与清理**

点击应用内「关闭代理」。它会停止代理进程、卸载 hosts 挂载、移除本次会话安装的 CA 并清理
代理环境变量。系统 CA 与 hosts 挂载仅对当前启动会话有效，重启设备也会自动恢复；测试结束
后仍应立即手动关闭代理。

**从源码构建（可选）**

从源码构建需要 Go 1.24+、JDK 17+、Android SDK build-tools 与一个平台 `android.jar`：

```powershell
$env:GO = '<go-executable>'
$env:JAVA_HOME = '<jdk-directory>'
$env:ANDROID_HOME = '<android-sdk-directory>'
python android-proxy-app\build_apk.py
```

输出为 `android-proxy-app/build/RhodesProxy.apk`。本地未提供签名变量时会生成保存在忽略目录中的
调试签名库；正式发布使用 CI 注入的固定签名密钥。详见
[`android-proxy-app/README.md`](android-proxy-app/README.md)。

### iOS 端（Windows 代理）

适用于在未修补的 iPhone/iPad 上运行游戏，并由同一局域网的 Windows PC 提供手动 HTTP 代理。

**前置条件**

- 仅支持低于 iOS/iPadOS `18.7.13` 与 `27.3.1` 的未修补设备。升级到修复版本后无法使用，
  也不应尝试绕过。
- 测试设备必须归你本人所有，且只在你可控的局域网内使用。
- PC 与 iPhone 连接同一局域网；关闭 iPhone 上的 VPN 与 iCloud Private Relay。
- PC 端启动器需要 Python 3.10+（仅标准库）。
- 一份有效的 `rhodes-posts.json`。
- 如需 Windows 防火墙放行，需以管理员身份运行 PowerShell，并显式提供手机所在网段的
  CIDR；不要对公网或 `0.0.0.0/0` 放行。

**启动**

在 PC 的 Release 压缩包解压目录运行（从源码仓库运行时将 `runtime` 替换为
`ios-proxy-on-windows`）：

```powershell
python runtime\start.py
```

启动器默认直接运行 `runtime\rhodes-ios-proxy.exe`。代理默认监听 `0.0.0.0:8463`，
且没有客户端认证；若仅在本机验证，可额外传入 `--host 127.0.0.1`。需要放行 Windows
防火墙时，在管理员 PowerShell 中运行：

```powershell
pwsh -File runtime\allow-firewall.ps1 -RemoteAddress '<phone-subnet-cidr>'
```

随后在 iPhone 的 Wi-Fi 详情中将「配置代理」设为「手动」：服务器填写运行代理的 PC 局域网
地址，端口填写 `8463`，认证选择关闭。启动游戏并进入目标页面。

**停止与清理**

- 测试完成后立即在 iPhone 的 Wi-Fi 设置中将手动代理改回「关闭」。
- 在 PC 终端按 `Ctrl+C` 停止前台代理；若使用后台模式，运行
  `pwsh -File runtime\stop.ps1`。
- 如需后台启动，可使用
  `pwsh -File runtime\run.ps1`。

**从源码构建（可选）**

仅在从源码仓库运行或修改代码后需要重新编译时，在仓库根目录传入 `--build`（需要 Go 1.22+）：

```powershell
python ios-proxy-on-windows\start.py --build
```

不要将真实网络地址、设备标识、证书私钥或代理日志写入仓库。完整参数与限制见
[`ios-proxy-on-windows/README.md`](ios-proxy-on-windows/README.md)。

### iOS 端（Linux 透明代理）

适用于受控隔离局域网中、本人拥有或获授权的未修补测试设备。与 Windows 实现不同，测试
设备无需填写手动代理或安装 CA；Linux 主机对显式传入或扫描后手动多选的每个目标 IPv4 做
单向 ARP 回复，并用独立 nftables 表把目标设备的 TCP/443 重定向到透明监听器、拒绝
UDP/443 以促使回退 TCP。透明监听器按 ClientHello SNI 复用 `shared/go/iosproxy` 对目标
域名终止 TLS 并改写，其他 TLS 原样透传。不传任何参数时会先要求多选网卡，再逐张扫描
所选网卡的 IPv4 子网并合并列出设备，要求交互式多选目标；两处都不会自动全选，也不会
默认接管整个子网。

该模块随 Release 提供 `ios-proxy-on-linux-amd64-<version>.zip`（`runtime/` 内含
`linux/amd64` 预编译二进制、`start.sh` 与模块 README，包根另有 `post-builder.html` 等
公共文档），也在源码仓库中提供。需要 root、`nft` 与隔离实验网络，且必须在实验 AP 关闭
IPv6（或确认目标域名无 AAAA）后使用；其它 Linux 架构可从源码构建。与 Windows 端的直观
差异如下：

- **接入与权限**：Windows 通过 iPhone Wi-Fi 手动代理接入，代理本身无需管理员权限，也不改
  ARP、路由、nftables 或 sysctl；Linux 采用透明重定向，需要 root，并临时改动 ARP、IPv4
  sysctl、独立 nft 表及临时 iptables 规则。
- **网卡与目标选择及风险**：`--iface` 可显式传入一张或多张网卡（逗号/空白分隔）并跳过
  网卡选择；省略时列出可自动扫描的接口（每张只有一个 IPv4 地址且掩码在 `/23`～`/30`）
  并要求交互式多选。`--phone-ip` 可显式传入一个或多个目标 IPv4 并跳过扫描；省略时逐张
  扫描所选网卡的 IPv4 子网、合并列出设备并要求交互式多选。选中多张网卡或多台设备即对
  其全部透明接管，只应选择本人拥有或获授权的网卡与设备；同一目标 IP 不能分配给多张网卡。
- **启动与清理**：Windows 使用 `start.py`（后台管理为 `run.ps1`/`stop.ps1`）；Linux 使用
  `start.sh`，非 root 时自动 sudo，按 `Ctrl+C` 会停止代理并恢复网络，异常退出后用
  `--cleanup` 恢复。
- **网络条件**：Windows 只需 PC 与 iPhone 网络互通；Linux 必须位于同一二层 IPv4 网段，
  且依赖关闭 IPv6 的隔离 AP/VLAN。

在 Release 压缩包解压目录运行（从源码仓库运行时将 `runtime` 替换为
`ios-proxy-on-linux`；Release 已包含 `linux/amd64` 二进制，从源码运行且尚未构建时在命令
末尾加 `--build`，需要 Go 1.22+）：

```bash
# 不传任何参数：先多选网卡，再扫描并多选目标设备
./runtime/start.sh

# 跳过网卡选择：扫描 eth0 与 wlan0 并合并列出设备供多选
./runtime/start.sh --iface eth0,wlan0

# 显式指定一张或多张网卡与一台或多台目标，跳过全部交互
./runtime/start.sh \
  --iface eth0,wlan0 \
  --phone-ip 198.51.100.23,203.0.113.23
```

将 `eth0`、`wlan0` 替换为通向测试设备的网卡，`198.51.100.23`、`203.0.113.23`（RFC 5737
示例）替换为实际目标 IPv4。交互流程会先要求输入网卡编号，再要求输入设备编号（均支持
`1,3`、`1-3` 或空格分隔，留空/`q`/`quit` 取消），不会自动全选。非交互环境必须同时显式
传 `--iface` 与 `--phone-ip`；多张网卡时 `--gateway` 不可用、`--addr` 只能绑定
`0.0.0.0`，缺少默认网关时需按网卡逐张输入网关。启动后测试设备直接连接实验 Wi-Fi 并打开
游戏即可。按 `Ctrl+C` 即安全退出并恢复所有已选网卡与目标的 ARP、iptables、nft 与 sysctl；
若进程异常退出，运行
`./runtime/start.sh --cleanup`。构建方式、参数、前置条件、清理流程与验证清单见
[`ios-proxy-on-linux/README.md`](ios-proxy-on-linux/README.md)。

## 核心行为

- 代理只对配置的目标域名执行页面/API 改写；其他 TLS 连接按原始字节透传。
- 页面与静态资源从真实上游获取，不在仓库或安装包中保存官方页面副本。
- 合成帖本地点赞态只存在于当前代理进程内；`category=favorites` 首屏会列出已点赞合成帖，
  切回 `all` 保持状态，重启代理后重置。
- `GET /api/posts`、`/api/categories`、`/api/emojis` 强制上游返回完整 200，剥离条件请求头，
  响应禁用缓存，避免分类切换或刷新命中 304 空响应。
- 配置格式与排序规则见 [`docs/posts-config.md`](docs/posts-config.md)。
- 构建器只包含兼容所需的协议常量和表情代码/Unicode 映射，不包含官方表情图、CDN 资源地址
  或页面代码；预览中的已知表情显示为代码标签。

## 构建、测试与发布

```powershell
$modules = 'shared\go\postsrewrite','shared\go\iosproxy','ios-proxy-on-linux','windows-proxy','android-proxy','ios-proxy-on-windows'
foreach ($module in $modules) {
    Push-Location $module
    go test ./... -count=1
    go vet ./...
    Pop-Location
}
python -m unittest discover -s post-builder -p "test_*.py" -v
python -m unittest discover -s scripts -p "test_*.py" -v
python scripts\check_public_tree.py
```

GitHub Actions 在 push/PR 时执行公开树审计、文档链接检查、Go 测试与构建检查、构建器
校验、Android 编译与各端压缩包打包校验；推送 `v*` 标签或手动触发 Release 工作流时，
构建并发布：

- `windows-proxy-amd64-<version>.zip`（含 `runtime/windows-proxy.exe`、启动器、证书脚本与
  模块 README）
- `ios-proxy-on-windows-amd64-<version>.zip`（含 `runtime/rhodes-ios-proxy.exe`、启动器、
  后台/防火墙脚本与模块 README）
- `ios-proxy-on-linux-amd64-<version>.zip`（含 `linux/amd64` 版 `runtime/rhodes-ios-proxy`、
  `runtime/start.sh` 与模块 README）
- `android-proxy-app-arm64-<version>.zip`（含固定签名的 `runtime/RhodesProxy.apk` 与模块
  README）
- `SHA256SUMS`

四个压缩包根目录均包含 `post-builder.html`、`docs/posts-config.md`、
`docs/troubleshooting.md`、`LICENSE` 与 `THIRD_PARTY_NOTICES.md`；实际运行文件统一位于
`runtime/`，不再使用与压缩包同名的目录。Release 不单独发布 exe 或 APK，除校验和外只提供
上述四个压缩包。

Windows、iOS 与 Linux 的 Go 可执行文件在 CI 中以 `CGO_ENABLED=0` 构建，避免额外的 C
运行时依赖；`ios-proxy-on-linux-amd64-<version>.zip` 内含 `linux/amd64` 静态二进制，
其它架构可从源码构建。发布压缩包内的可执行文件、APK 与启动器统一位于 `runtime/`，
共享配置/排障文档位于解压目录的 `docs/`，构建器位于包根。

固定签名 APK 需要维护者在 GitHub Secrets 配置
`ANDROID_KEYSTORE_BASE64`、`ANDROID_KEYSTORE_PASSWORD`、`ANDROID_KEY_ALIAS` 与
`ANDROID_KEY_PASSWORD`。仓库永不保存签名库或密码。

## 已知限制

- 合成帖不写入远端服务器，无法评论；本地点赞和收藏状态在代理重启后重置。
- 官方接口没有发布时间字段；显示顺序由每条配置的 `index` 与同索引插入顺序决定。
- Android 方案仅支持已 Root 的 arm64 设备，依赖 hosts bind mount 与临时系统 CA；重启或
  关闭代理后需要重新开启。
- `ios-proxy-on-windows` 与 `ios-proxy-on-linux` 仅支持低于 iOS/iPadOS `18.7.13` 与
  `27.3.1` 的未修补设备；修复后的系统不会受该实现影响，也不应尝试绕过。
- `ios-proxy-on-linux` 只处理所选网卡与目标的 IPv4 ARP、TCP/443 与 UDP/443，不自动全选
  或默认接管整个子网；自动扫描对每张所选网卡要求只有一个 IPv4 地址且掩码长度在
  `/23`～`/30`，可能漏掉未进入 ARP 表的设备；非交互环境必须同时显式传入 `--iface` 与
  `--phone-ip`，多网卡时 `--gateway` 不可用且 `--addr` 只能绑定 `0.0.0.0`。它不实现
  IPv6/NDP；实验 AP 的 IPv6 未关闭或目标域名存在 AAAA 时不能视为覆盖完整。
- `ios-proxy-on-linux` 的 Release 预编译包仅提供 `linux/amd64`；其它架构需从源码构建。
- 预编译 Windows 二进制未做代码签名，可能出现 SmartScreen 提示。
- 本项目不保证任何第三方服务持续可用；接口变化可能需要更新兼容逻辑。

## 文档与社区

- [`CHANGELOG.md`](CHANGELOG.md)：版本历史与升级/迁移说明，包含 Release 命名和 `runtime/`
  布局等破坏性变化。
- [`CONTRIBUTING.md`](CONTRIBUTING.md)：开发环境、本地检查、代码约定、脱敏规则与发布约定。
- [`docs/troubleshooting.md`](docs/troubleshooting.md)：各端常见故障、退出核验、异常清理与
  提交反馈前的脱敏清单。
- [`SECURITY.md`](SECURITY.md)：漏洞私密报告渠道、双用途研究代码边界与证书生命周期风险。
- [`.github/ISSUE_TEMPLATE/`](.github/ISSUE_TEMPLATE/) 与
  [`.github/pull_request_template.md`](.github/pull_request_template.md)：Issue 与 PR 模板；
  提交前请移除真实网络信息、设备标识、证书、配置、日志与凭据。

## 许可

项目源代码采用 [MIT License](LICENSE)，版权人为 Studio Hos7llo。第三方参考项目审计、Go
运行时许可和官方素材边界见 [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md)。

## English Summary

罗德岛动态频道 - 贴文本地改写工具 is an unofficial, local research toolkit for
rewriting a webview feed on Windows, Android and unpatched iOS/iPadOS. It contains a
shared Go rewrite core, per-install certificate generation, a single-file offline
configuration builder and Windows/Android/iOS proxy implementations.

The iOS research proxy has two implementations: a Windows manual HTTP-CONNECT proxy in
`ios-proxy-on-windows/` and a Linux transparent ARP/nftables implementation in
`ios-proxy-on-linux/`. The Linux module requires root on an isolated L2 network,
temporarily modifies host networking for explicitly listed or interactively selected
targets, and is released as `ios-proxy-on-linux-amd64-<version>.zip` (with `<version>` such
as `v1.1.3`) with a prebuilt `linux/amd64` binary, launcher, and module docs under
`runtime/`, plus the shared offline configuration builder at the archive root. Passing
comma-separated `--iface` values skips the interface prompt; omitting it lists
auto-scannable Ethernet interfaces (each with a single IPv4 address and prefix length
`/23`–`/30`) for interactive multi-select. Passing comma-separated `--phone-ip` values
skips discovery; omitting it scans each selected interface's subnet, merges the discovered
devices, and requires an interactive multi-select in the terminal. It never auto-selects
all interfaces or devices. With multiple interfaces, `--gateway` is unavailable and
`--addr` must bind `0.0.0.0`.
The Windows iOS proxy bundle is released as `ios-proxy-on-windows-amd64-<version>.zip`,
with runtime files under `runtime/`.

Each archive also contains `docs/posts-config.md` and `docs/troubleshooting.md` at the
archive root. See `CHANGELOG.md`, `CONTRIBUTING.md`, `SECURITY.md` and
`docs/troubleshooting.md` for release history, development checks, security boundaries
and troubleshooting.

The project has no affiliation with or authorization from Hypergryph or Yostar. Its
use may violate applicable service agreements and platform rules; read the Chinese
notice at the top and use it only at your own risk on devices, accounts and networks
you own or are explicitly authorized to test.

No official game HTML, scripts, artwork, feeds, copy or other game assets are included.
The repository also excludes unlicensed reference implementations and all personal
configurations, logs and private keys. Every installation generates its own local CA and
180-day leaf certificate; private key material is never committed. Trusting a local CA
(Windows/Android) or enabling the unpatched iOS MitM proxy weakens TLS trust boundaries:
protect generated private keys, restrict network exposure and remove all certificates and
proxy settings after testing. See `SECURITY.md` for details.

Prebuilt release bundles cover Windows, iOS, Linux (transparent iOS proxy) and Android:
the platform executables or signed Android APK together with their helpers, module docs,
the offline single-page configuration builder and license files. Releases publish only
the four ZIP bundles and `SHA256SUMS`; standalone executables and APKs are not attached.
Go is required only when building from source.

Source code is licensed under MIT; see `THIRD_PARTY_NOTICES.md` for third-party notices
and provenance details.
