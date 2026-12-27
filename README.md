# Rhodes WebView Local Rewrite Toolkit

一个只在本机运行的页面与配置改写工具集，包含 Windows、Android 与 iOS
三端实现、共享 Go 核心、单文件配置构建器和完整文档。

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
  （Windows 运行 `windows-proxy\uninstall-ca.cmd`，Android 在应用内关闭代理并确认完成清理）。
- **Android Root 会削弱设备隔离。** 应用需要 KernelSU 或 Magisk 的超级用户权限，并执行
  hosts bind mount 与临时系统 CA 安装。Root 环境下的恶意应用或被入侵的进程可能读取代理
  私钥、篡改配置与脚本，或干扰挂载和代理行为。请只在可信、可接受相应风险的设备上使用。
- **iOS 模块属于 MitM 研究代码，且默认监听局域网。** 它会利用未修补系统的证书校验行为
  解密并改写目标域名的 TLS 流量；代理默认监听 `0.0.0.0:8463` 且没有客户端认证，同一网络
  中可访问该端口的设备可能借道该代理。请仅在本人设备与受控局域网中使用，用防火墙把来源
  限制到手机网段，切勿暴露到公网或公共 Wi-Fi；测试后立即关闭 iPhone 手动代理并停止 PC
  端进程。
- **异常退出可能残留代理配置。** 系统 PAC（`AutoConfigURL`）、Wi-Fi 手动代理、hosts 挂载
  与临时证书在崩溃、断电或被强制终止时可能未清理。请按各端「停止与清理」步骤检查并恢复，
  不要在代理仍开启时继续日常使用设备。
- **配置、日志与证书可能包含敏感信息。** `rhodes-posts.json` 会内嵌你选择的头像、配图和
  文案，代理日志及本地证书也可能泄露设备或网络信息。不要将它们提交到公开仓库或发送给他人。

## 组件

| 目录 | 作用 |
| --- | --- |
| `shared/go/postsrewrite` | 三端共用的配置校验、feed 改写、资源路由、本地点赞态与热加载逻辑 |
| `shared/go/postsrewrite/certgen` | 每台设备独立生成 CA 与 180 天服务器证书 |
| `windows-proxy/` | Windows 本地受信任 CA + PAC + HTTPS CONNECT 重写代理 |
| `android-proxy/` | Android 本地 HTTPS 反向代理（Go） |
| `android-app/` | 带 Root 开关、配置导入与证书初始化的 Android 应用源码 |
| `ios-cve-proxy/` | 面向未修补 iOS/iPadOS 的本地 HTTPS 研究代理（独立重写） |
| `post-builder/` | 纯前端单文件帖子配置生成器源码与构建产物 |
| `docs/posts-config.md` | 配置格式、排序语义、富文本语法与代理行为规范 |

## 环境要求总览

- **Windows 端**：Windows 10/11 与 PowerShell；启动器需要 Python 3.10+（仅标准库）。
- **Android 端**：Android 8.0（API 26）及以上、arm64（`arm64-v8a`）设备，已通过
  KernelSU 或 Magisk 获取 Root 并授权给本应用。
- **iOS 端**：仅支持低于 iOS/iPadOS `18.7.13` 与 `27.3.1` 的未修补设备；PC 端启动器
  需要 Python 3.10+（仅标准库）。
- **源码构建**：Windows 与 iOS 模块需要 Go 1.22+；Android 代理与 APK 需要 Go 1.24+、
  JDK 17+ 与 Android SDK（build-tools 和一个平台 `android.jar`）。

## 快速开始

Release 提供 `windows-proxy.zip`、`ios-cve-proxy.zip` 与 `android-proxy.zip`，包内已包含
对应可执行文件或 APK、启动器或辅助脚本，以及可直接打开的 `post-builder.html`。解压后可
直接按对应平台指引运行。三端使用同一份配置文件，运行流程彼此独立，选择游戏所在平台即可。

### 准备配置（三端通用）

直接打开 `post-builder/post-builder.html`（Release 压缩包根目录中为 `post-builder.html`），
添加帖子、导入头像和配图，然后导出 `rhodes-posts.json`。修改构建器源码后可重新生成：

```powershell
python post-builder\build.py
```

`rhodes-posts.json` 会包含你选择的图片和个人内容，因此仓库默认忽略所有同名文件；
请勿将自己的配置提交到公开仓库。三端都会在启动或导入时校验配置；运行中修改会按文件状态热加载，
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

在仓库根目录或 Release 压缩包解压目录运行：

```powershell
python windows-proxy\start.py --config rhodes-posts.json
```

启动器默认直接运行 `windows-proxy\windows-proxy.exe`，校验配置后在
`%LOCALAPPDATA%\rhodes-webview\certs` 生成每台设备独有的 CA 与 180 天叶证书，通过 UAC
将 CA 写入 `LocalMachine\Root`，并临时把 `ak-webview.hypergryph.com` 的 PAC 指向
`127.0.0.1:8464`。启动后请完全退出并重新打开 Windows 版游戏。

**停止与清理**

- 在运行启动器的终端按 `Ctrl+C`：停止代理并恢复原 PAC。
- 若启动器异常退出：运行 `python windows-proxy\stop.py` 恢复 PAC。
- 测试结束后务必运行 `windows-proxy\uninstall-ca.cmd`，按 UAC 提示移除本地根 CA；
  不要长期保留该信任。

**从源码构建（可选）**

仅在从源码运行或修改代码后需要重新编译时，传入 `--build`（需要 Go 1.22+）：

```powershell
python windows-proxy\start.py --config rhodes-posts.json --build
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

安装 APK（下例中 `<apk-path>` 为 Release 的 `android-proxy.zip` 解压出的
`android-app\RhodesProxy.apk`，或本地构建产物 `android-app\build\RhodesProxy.apk`）：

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
python android-app\build_apk.py
```

输出为 `android-app/build/RhodesProxy.apk`。本地未提供签名变量时会生成保存在忽略目录中的
调试签名库；正式发布使用 CI 注入的固定签名密钥。详见
[`android-app/README.md`](android-app/README.md)。

### iOS 端

适用于在未修补的 iPhone/iPad 上运行游戏，并由同一局域网的 PC 提供代理。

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

在 PC 的仓库根目录或 Release 压缩包解压目录运行：

```powershell
python ios-cve-proxy\start.py --config rhodes-posts.json
```

启动器默认直接运行 `ios-cve-proxy\rhodes-ios-proxy.exe`。代理默认监听 `0.0.0.0:8463`，
且没有客户端认证；若仅在本机验证，可额外传入 `--host 127.0.0.1`。需要放行 Windows
防火墙时，在管理员 PowerShell 中运行：

```powershell
pwsh -File ios-cve-proxy\allow-firewall.ps1 -RemoteAddress '<phone-subnet-cidr>'
```

随后在 iPhone 的 Wi-Fi 详情中将「配置代理」设为「手动」：服务器填写运行代理的 PC 局域网
地址，端口填写 `8463`，认证选择关闭。启动游戏并进入目标页面。

**停止与清理**

- 测试完成后立即在 iPhone 的 Wi-Fi 设置中将手动代理改回「关闭」。
- 在 PC 终端按 `Ctrl+C` 停止前台代理；若使用后台模式，运行
  `pwsh -File ios-cve-proxy\stop.ps1`。
- 如需后台启动，可使用 `pwsh -File ios-cve-proxy\run.ps1 -Config rhodes-posts.json`。

**从源码构建（可选）**

仅在从源码运行或修改代码后需要重新编译时，传入 `--build`（需要 Go 1.22+）：

```powershell
python ios-cve-proxy\start.py --config rhodes-posts.json --build
```

不要将真实网络地址、设备标识、证书私钥或代理日志写入仓库。完整参数与限制见
[`ios-cve-proxy/README.md`](ios-cve-proxy/README.md)。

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
$modules = 'shared\go\postsrewrite','windows-proxy','android-proxy','ios-cve-proxy'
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

GitHub Actions 在 push/PR 时执行公开树审计、Go 测试与构建检查、构建器校验、Android 编译
与三端压缩包打包校验；推送 `v*` 标签或手动触发 Release 工作流时，构建并发布：

- `windows-proxy.zip`（含 `windows-proxy.exe`、启动器、证书脚本与模块 README）
- `ios-cve-proxy.zip`（含 `rhodes-ios-proxy.exe`、启动器、后台/防火墙脚本与模块 README）
- `android-proxy.zip`（含固定签名的 `android-app/RhodesProxy.apk` 与模块 README）
- `SHA256SUMS`

三个压缩包根目录均包含 `post-builder.html`、`docs/posts-config.md`、`LICENSE` 与
`THIRD_PARTY_NOTICES.md`。Release 不单独发布 exe 或 APK，除校验和外只提供上述三个压缩包。

Windows 与 iOS 的 Go 可执行文件在 CI 中以 `CGO_ENABLED=0` 构建，避免额外的 C 运行时
依赖；发布压缩包按本仓库目录结构组织，可执行文件、APK 与启动器位于各自模块目录中。

固定签名 APK 需要维护者在 GitHub Secrets 配置
`ANDROID_KEYSTORE_BASE64`、`ANDROID_KEYSTORE_PASSWORD`、`ANDROID_KEY_ALIAS` 与
`ANDROID_KEY_PASSWORD`。仓库永不保存签名库或密码。

## 已知限制

- 合成帖不写入远端服务器，无法评论；本地点赞和收藏状态在代理重启后重置。
- 官方接口没有发布时间字段；显示顺序由每条配置的 `index` 与同索引插入顺序决定。
- Android 方案仅支持已 Root 的 arm64 设备，依赖 hosts bind mount 与临时系统 CA；重启或
  关闭代理后需要重新开启。
- `ios-cve-proxy` 仅支持低于 iOS/iPadOS `18.7.13` 与 `27.3.1` 的未修补设备；修复后的
  系统不会受该实现影响，也不应尝试绕过。
- 预编译 Windows 二进制未做代码签名，可能出现 SmartScreen 提示。
- 本项目不保证任何第三方服务持续可用；接口变化可能需要更新兼容逻辑。

## 许可

项目源代码采用 [MIT License](LICENSE)，版权人为 Studio Hos7llo。第三方参考项目审计、Go
运行时许可和官方素材边界见 [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md)。

## English Summary

Rhodes WebView Local Rewrite Toolkit is an unofficial, local-only research toolkit for
rewriting a webview feed on Windows, Android and unpatched iOS/iPadOS. It contains a
shared Go rewrite core, per-install certificate generation, a single-file offline
configuration builder and a Windows/Android/iOS proxy implementation.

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

Prebuilt release bundles cover Windows, iOS and Android: the platform executables or
signed Android APK together with their helpers, module docs, the offline configuration
builder and license files. Releases publish only the three ZIP bundles and
`SHA256SUMS`; standalone executables and APKs are not attached. Go is required only when
building from source.

Source code is licensed under MIT; see `THIRD_PARTY_NOTICES.md` for third-party notices
and provenance details.
