# Rhodes WebView Local Rewrite Toolkit

一个只在本机运行的页面与配置改写工具集，包含 Windows、Android 与 iOS
三端实现、共享 Go 核心、单文件配置构建器和完整文档。

> **非官方项目与安全声明**
>
> 本项目与 Hypergryph、Yostar、《明日方舟》或其关联方无任何隶属或授权关系。
> 项目名称仅用于说明兼容目标；相关商标、游戏客户端、页面、图片、文案与其他游戏资源
> 均归其权利人所有。本仓库不包含、不提供任何官方游戏素材或第三方参考实现代码。
>
> 请只在自己拥有或已获明确授权的设备、账号和网络上使用，并遵守适用法律、服务条款与
> 平台规则。iOS 模块属于双用途安全研究代码，包含实际 MitM 行为，详见
> [`SECURITY.md`](SECURITY.md)。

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

## 运行要求

- Go 1.24+（`android-proxy` 的 `go.mod` 要求 1.24；其余模块要求 1.22+）。
- Python 3.10+，只使用标准库（启动器、构建器生成与测试）。
- Windows 代理启动器需要 Windows 10/11 与 PowerShell。
- 构建 Android APK 需要 JDK 17+ 与 Android SDK（build-tools 和一个平台 `android.jar`）。
- 运行页面无需 Node.js、浏览器扩展或第三方抓包工具。

## 快速开始

### 1. 创建配置

直接打开 `post-builder/post-builder.html`，添加帖子、导入头像和配图，然后导出
`rhodes-posts.json`。修改构建器源码后可重新生成：

```powershell
python post-builder\build.py
```

`rhodes-posts.json` 会包含你选择的图片和个人内容，因此仓库默认忽略所有同名文件；
不要把自己的配置提交到公开仓库。

三端代理都要求启动时存在有效配置；建议先校验：

```powershell
cd windows-proxy
go run . -validate-config ..\rhodes-posts.json
```

运行中修改配置会按文件状态热加载；重新加载失败时保留上一份有效配置。

### 2. Windows 本地代理

在项目根目录运行：

```powershell
python windows-proxy\start.py --config rhodes-posts.json
```

首次运行会：

1. 校验配置；缺失或非法配置会直接退出，不修改系统设置。
2. 在当前用户目录 `%LOCALAPPDATA%\rhodes-webview\certs` 生成唯一 CA 和 180 天叶证书。
3. 通过 UAC 将 CA 写入 `LocalMachine\Root`。
4. 临时配置当前用户 PAC，仅将 `ak-webview.hypergryph.com` 指向本地代理。
5. 启动 `windows-proxy.exe`。

按 `Ctrl+C` 停止代理并恢复原 PAC。异常退出可用 `python windows-proxy\stop.py` 清理；
测试结束后运行 `python windows-proxy\uninstall-ca.ps1`（或 UAC 包装命令
`windows-proxy\uninstall-ca.cmd`）移除本地 CA。详见
[`windows-proxy/README.md`](windows-proxy/README.md)。

### 3. Android 应用

使用本机已有工具构建：

```powershell
$env:GO = '<go-executable>'
$env:JAVA_HOME = '<jdk-directory>'
$env:ANDROID_HOME = '<android-sdk-directory>'
python android-app\build_apk.py
```

产物为 `android-app/build/RhodesProxy.apk`。本地未提供签名变量时会生成只保存在忽略目录中的
调试签名库；正式发布使用 CI 注入的固定签名密钥。安装：

```powershell
adb -s <device-serial> install -r android-app\build\RhodesProxy.apk
```

应用需要 KernelSU 或 Magisk Root 权限。首次点击「开启代理」时会在手机端生成独立 CA 与
叶证书、安装仅当前会话有效的测试 CA、为目标域名建立 hosts bind mount 并启动本地代理；
「关闭代理」会停止进程、卸载 hosts 挂载并清理该 CA。应用默认以空配置启动，可在应用内导入
构建器导出的 JSON。详见 [`android-app/README.md`](android-app/README.md)。

### 4. iOS 代理

> 仅用于你自己拥有且未修补的测试设备。不要把 Wi-Fi 代理指向不可信主机；不要把该代理用于
> 他人的设备或流量。详细警告见 [`ios-cve-proxy/README.md`](ios-cve-proxy/README.md)。

在 PC 上运行：

```powershell
python ios-cve-proxy\start.py --config rhodes-posts.json
```

默认监听 `0.0.0.0:8463`，与原先行为保持一致。随后在 iPhone Wi-Fi 设置中手动配置该 PC 的
局域网地址与端口 `8463`。如需 Windows 防火墙放行，在管理员 PowerShell 中显式提供你所在
网络的 CIDR：

```powershell
pwsh -File ios-cve-proxy\allow-firewall.ps1 -RemoteAddress '<phone-subnet-cidr>'
```

超级管理员权限、网络地址和设备版本均不应写入仓库。测试后立即关闭 iPhone 手动代理；
PC 端可用 `pwsh -File ios-cve-proxy\stop.ps1` 停止后台进程。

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

GitHub Actions 在 push/PR 时执行公开树审计、Go 测试与构建检查、构建器校验和 Android 编译；
推送 `v*` 标签或手动触发 Release 工作流时，构建并发布：

- `windows-proxy.exe`（未签名）
- `rhodes-ios-proxy.exe`（未签名）
- `RhodesProxy.apk`（固定签名）
- `SHA256SUMS`

固定签名 APK 需要维护者在 GitHub Secrets 配置
`ANDROID_KEYSTORE_BASE64`、`ANDROID_KEYSTORE_PASSWORD`、`ANDROID_KEY_ALIAS` 与
`ANDROID_KEY_PASSWORD`。仓库永不保存签名库或密码。

## 已知限制

- 合成帖不写入远端服务器，无法评论；本地点赞和收藏状态在代理重启后重置。
- 官方接口没有发布时间字段；显示顺序由每条配置的 `index` 与同索引插入顺序决定。
- Android 方案依赖 Root、hosts bind mount 与临时系统 CA；重启或关闭代理后需要重新开启。
- `ios-cve-proxy` 依赖特定未修补系统行为，修补后的设备不会受该实现影响，也不应尝试绕过。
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

No official game HTML, scripts, artwork, feeds, copy or other game assets are included.
The repository also excludes unlicensed reference implementations and all personal
configurations, logs and private keys. Every installation generates its own local CA and
180-day leaf certificate; private key material is never committed.

Use this project only on devices, accounts and networks you own or are explicitly
authorized to test. The iOS module is dual-use security research code and may be subject
to platform or legal restrictions. Source code is licensed under MIT; see
`THIRD_PARTY_NOTICES.md` for third-party notices and provenance details.
