# iOS 本地 HTTPS 研究代理（Windows 实现）

> **高风险与合规提示**
>
> 本模块复现 CVE-2026-114015 所描述的证书校验行为，属于可实际执行 MitM 的双用途安全
> 研究代码。仅可在你本人拥有、且未修补的测试设备与受控局域网中使用。不得用于他人设备、
> 账号或网络；使用前确认当地法律、服务条款与 GitHub 平台政策。发布编译产物可能触发平台
> 内容审查。测试结束应立即关闭 iPhone 手动代理并停止 PC 端进程。

> **路径约定**：源码仓库中本模块位于 `ios-proxy-on-windows/`；Release 压缩包内实际运行
> 文件统一位于 `runtime/`。下文启动与管理命令按 Release 解压目录书写，从源码仓库运行时
> 请将 `runtime` 替换为 `ios-proxy-on-windows`。

## 范围

- 目标系统：低于 iOS/iPadOS 18.7.13 与 27.3.1 的未修补测试设备（含对应受影响分支版本）。
- 运行位置：PC 端作为 iPhone Wi-Fi 手动 HTTP 代理，默认监听 `0.0.0.0:8463`。
- 实现来源：根据公开漏洞行为独立重写，仅使用 Go 标准库；不包含任何未授权参考仓库的
  代码、二进制或测试素材。
- 不打包官方页面、脚本、图片或 feed；页面直接从真实上游转发。

## 开始前准备

1. PC 端启动器需要 Python 3.10+（仅标准库）；仅从源码重新构建时需要 Go 1.22+。
2. 准备有效的 `rhodes-posts.json`。可使用 `post-builder` 生成，或先创建空配置：

   ```json
   {"version":1,"kind":"rhodes-posts","posts":[]}
   ```

3. PC 与测试 iPhone 连接到同一受控局域网；关闭 iPhone 上的 VPN 与 iCloud Private Relay。
4. 确认测试设备属于你本人且未安装该漏洞修复版本。
5. 需要放行防火墙时，在管理员 PowerShell 中显式传入手机所在网段的 CIDR：

   ```powershell
   pwsh -File runtime\allow-firewall.ps1 -RemoteAddress '<phone-subnet-cidr>'
   ```

## 启动

Release 的 `ios-proxy-on-windows-amd64-<version>.zip`（`<version>` 为带小写 `v` 前缀的
发布版本，例如 `v1.1.3`）内，`runtime/` 目录包含 `rhodes-ios-proxy.exe`、启动器、后台与
防火墙脚本、模块 README；压缩包根层另有 `post-builder.html`、`docs/posts-config.md`、
`docs/troubleshooting.md` 与许可文件。解压后把 `rhodes-posts.json` 放在解压目录根层并运行：

```powershell
python runtime\start.py
```

启动器默认直接运行 `runtime\rhodes-ios-proxy.exe`。仅从源码仓库运行或修改代码后需要重新
编译时，在仓库根目录传入 `--build`（需要 Go 1.22+）：

```powershell
python ios-proxy-on-windows\start.py --build
```

可选参数：

```text
--host 0.0.0.0
--port 8463
--config <path>          # 可选；默认解压/仓库根目录 rhodes-posts.json
--targets ak-webview.hypergryph.com
--build                  # 从源码重新构建（需要 Go 1.22+）
--no-build               # 兼容旧参数；当前默认直接使用已有可执行文件
--control                # 本机测试：发送可解析叶证书，iPhone 会拒绝
--insecure-upstream      # 仅测试：跳过代理到上游的证书校验
```

`start.py` 默认读取解压/仓库根目录的 `rhodes-posts.json`，也可用 `--config <path>` 覆盖；
始终要求有效配置，文件缺失或非法时退出。默认监听保持 `0.0.0.0:8463`；如只在本机测试，
可显式使用 `--host 127.0.0.1`。

后台启动与 PID 管理可使用：

```powershell
pwsh -File runtime\run.ps1
pwsh -File runtime\stop.ps1
```

`run.ps1` 默认直接使用已有可执行文件；需要从源码重新构建时，在仓库根目录运行
`pwsh -File ios-proxy-on-windows\run.ps1 -Build`。它默认读取解压/仓库根目录的
`rhodes-posts.json`，可用 `-Config <path>` 覆盖。

## iPhone 设置

1. 打开 Wi-Fi 网络详情 → 配置代理 → 手动。
2. 服务器填写运行代理的 PC 局域网地址，端口填写 `8463`，认证关闭。
3. 启动游戏并进入目标动态频道。
4. 验证完成后把配置代理改回“关闭”。

请勿把真实网络地址写入仓库或公开截图；日志也不记录查询令牌与请求正文。

## 工作方式

- 接收 HTTP `CONNECT`，读取 TLS ClientHello 与 SNI。
- 对配置的目标 SNI：
  - 缓存真实上游证书链；
  - 使用每次启动随机生成的密钥与畸形叶证书完成 TLS 握手；
  - 向客户端发送 `[畸形叶证书, 真实上游链]`；
  - 将解密后的 HTTP 请求转发到真实上游。
- 其他 SNI 或无 SNI 流量按原始 TLS 字节直接隧道转发，不解密、不改写。
- `GET /api/posts` 按 `rhodes-posts.json` 进行列表改写；分类切换与刷新 API 强制完整 200、
  禁用缓存。
- 本地 `/__rhodes/assets/...` 提供配置内嵌图片；合成帖 `favorite` 在本地响应并仅在当前进程
  内维护点赞状态；`mark-read` 的合成 ID 改写为真实官方首帖 ID。
- 只记录启动、连接错误、握手与改写计数等必要状态，不输出请求正文、查询参数或认证令牌。
- 配置热加载失败时保持上一份有效配置。

配置字段、排序与富文本语法见 [`../docs/posts-config.md`](../docs/posts-config.md)。

## 与 Linux 实现的差异

本实现与源码仓库中 `ios-proxy-on-linux/` 的 Linux 透明实现（单独发布为
`ios-proxy-on-linux-amd64-<version>.zip`）共用 `shared/go/iosproxy` 中的证书、SNI 解析与
改写逻辑，但接入方式不同：

- **Windows（本模块）**：作为普通 HTTP `CONNECT` 代理运行，需要在 iPhone 的 Wi-Fi
  设置中手动填写代理服务器和端口 `8463`；PC 不需要 root，也不修改路由器、ARP、nftables
  或系统转发设置。启动与构建使用 `start.py`，后台管理使用 `run.ps1` / `stop.ps1`。
  发布包为 `ios-proxy-on-windows-amd64-<version>.zip`。
- **Linux（透明模块）**：iPhone 不配置任何代理或 CA；Linux 须位于同一二层局域网（最好
  有线接入隔离 AP），以 root 运行（`start.sh` 在非 root 时自动 sudo），通过单向 ARP 回复 +
  独立 nftables 表把所选目标的 TCP/443 重定向到本地透明监听器并拒绝 UDP/443。不传
  `--iface` 时会先列出可自动扫描的网卡（每张恰好一个 IPv4 且掩码在 `/23`～`/30`）并要求
  终端多选；`--iface` 可显式传入一个或多个逗号分隔网卡以跳过选择。`--phone-ip` 可传入
  一个或多个目标地址并跳过扫描；省略时会逐张扫描所选网卡子网、合并列出设备并要求终端
  多选目标（不会自动全选）。多张网卡时不能使用 `--gateway`，`--addr` 只能绑定 `0.0.0.0`。
  启动示例（发布包内为 `./runtime/start.sh`，源码仓库为
  `./ios-proxy-on-linux/start.sh`）：`./runtime/start.sh`（依次多选网卡与目标）或
  `./runtime/start.sh --iface eth0,wlan0 --phone-ip 198.51.100.23,203.0.113.23`
  （显式网卡与目标，跳过交互）。选中多张网卡或多台设备即全部透明接管，只应选择本人拥有
  或获授权的网卡与设备。按 `Ctrl+C` 安全恢复所有目标的网络状态；更适合受控隔离的
  AP/实验网络，且要求关闭 AP 的 IPv6 或确认目标域名没有 AAAA。发布包为
  `ios-proxy-on-linux-amd64-<version>.zip`（`linux/amd64` 预编译二进制，`<version>` 同样带
  小写 `v` 前缀）。
- 两者目标设备与适用范围相同：仅限本人拥有、低于 iOS/iPadOS `18.7.13` 与 `27.3.1`
  的未修补测试设备。

## 本地验证

```powershell
cd ios-proxy-on-windows
go test ./... -count=1
go vet ./...

cd ..\shared\go\iosproxy
go test ./... -count=1
go vet ./...
```

本目录测试覆盖 CONNECT 入口、非目标 SNI 透传与错误请求；证书结构、ClientHello/SNI、
MITM 与改写逻辑测试位于 `shared/go/iosproxy`。测试不需要访问外部网络或依赖静态证书文件。

连接失败、防火墙、后台日志与停止问题见
[`../docs/troubleshooting.md`](../docs/troubleshooting.md)。
