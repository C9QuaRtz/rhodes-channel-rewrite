# iOS 透明 HTTPS 研究代理（Linux 实现）

> **高风险与合规提示**
>
> 本模块与 Windows 实现共享证书校验行为复现代码，属于可实际执行 MitM 的双用途安全研究
> 代码。仅可在你本人拥有、且未修补的测试设备与受控隔离局域网中使用。不得用于他人设备、
> 账号或网络；使用前确认当地法律、服务条款与 GitHub 平台政策。
>
> Linux 模式需要 root，运行期间会临时修改单个测试手机的 ARP 映射、添加独立 nftables 表、
> 插入作用域受限的 iptables 规则并调整 IPv4 sysctl。不要在生产网络或公共 Wi-Fi 中运行；
> 正常前台运行时按 `Ctrl+C` 或发送 `SIGTERM` 会恢复网络状态，异常退出后应使用
> `--cleanup` 并核验残留。

## 范围

- 目标系统：低于 iOS/iPadOS 18.7.13 与 27.3.1 的未修补测试设备。
- 运行位置：位于与 iPhone 同一二层 IPv4 局域网的 Linux 主机（最好有线接入隔离 AP）。
- 接入方式：iPhone 无需配置手动 HTTP 代理，也无需安装 CA 或描述文件；Linux 对单个显式
  指定的 IPv4 地址做单向 ARP 回复，将目标手机的 TCP/443 重定向到本地透明 TLS 监听器，
  并拒绝 UDP/443 以促使 HTTP/3 回退到 TCP。
- SNI 分流：仅对配置的目标 SNI 终止 TLS 并执行页面/API 改写；其他 TLS、无 SNI、非 TLS
  或无法解析的流按原始字节转发，不进行 TLS 解密。
- 实现来源：与 Windows 实现共用 `shared/go/iosproxy` 中的证书、ClientHello/SNI 与改写
  服务逻辑；Linux 网络适配代码仅通过 `//go:build linux` 构建。不包含任何未授权参考仓库的
  代码、二进制或测试素材；不打包官方页面、脚本、图片或 feed。
- 发布方式：Release 提供 `ios-proxy-on-linux.zip`，包内含 `ios-proxy-on-linux/` 目录
  （`linux/amd64` 预编译 `rhodes-ios-proxy`、`start.sh` 与模块 README）以及包根的静态单页
  配置构建器 `post-builder.html`、`docs/posts-config.md` 与许可文件。其它 Linux 架构需从
  源码构建。

## 前置条件

1. 测试 iPhone 归你本人所有，系统低于上述修复版本，并连接受控实验 Wi-Fi。
2. 关闭 iPhone 上的 VPN、iCloud Private Relay / “Limit IP Address Tracking”，并避免
   蜂窝数据自动接管。
3. 实验 AP/VLAN 必须关闭 IPv6（至少不发布 IPv6 RA/DHCPv6 或默认路由），或已确认目标域名
   不返回 AAAA 且系统不会走 IPv6。ARP 与当前 nft 规则只覆盖 IPv4，存在 IPv6 路径时不能
   视为完整覆盖。
4. Linux 网卡须为已启用的非回环以太网接口（6 字节 MAC），与 iPhone 在同一 IPv4 子网，
   且二层路径可达；AP 不得开启 client isolation/AP isolation，交换机不得阻断实验 ARP。
   通常还需要有到外网的默认路由，以便自动推断网关并转发非目标流量。
5. Linux 主机需要 root（`CAP_NET_ADMIN` + `CAP_NET_RAW`）与 `nft` 命令；Go 1.22+ 仅在
   从源码构建时需要。若存在 `iptables`，程序会插入两条作用域受限的临时 ACCEPT 规则；
   若系统没有 `iptables`，会给出警告并跳过。
6. 准备有效的 `rhodes-posts.json`（可用 `post-builder` 生成，或先使用空配置
   `{"version":1,"kind":"rhodes-posts","posts":[]}`）。
7. 建议先用只读命令确认网卡、IPv4、默认路由、邻居表、nft 与 sysctl，并检查现有防火墙
   策略；不要将实际局域网地址、MAC 或设备标识写入仓库。

## 启动

在 Release 解压目录或仓库根目录放置 `rhodes-posts.json`，然后运行（Release 已带
`linux/amd64` 预编译二进制；从源码运行且尚未构建时在命令末尾加 `--build`，需要 Go 1.22+）：

```bash
./ios-proxy-on-linux/start.sh \
  --iface eth0 \
  --phone-ip 198.51.100.23 \
  --config rhodes-posts.json
```

- `--iface` 替换为通向测试 iPhone 的本机网卡；`198.51.100.23` 是 RFC 5737 文档示例地址，
  必须替换为该测试 iPhone 当前的 IPv4。
- `--config` 的相对路径按 Release 解压目录或仓库根目录解析，也可传入绝对路径。
- `--build` 仅用于从源码构建：在 `ios-proxy-on-linux/` 内执行
  `CGO_ENABLED=0 go build -trimpath`，生成被忽略的 `rhodes-ios-proxy` 二进制；Release
  预编译包直接使用已有的 `linux/amd64` 二进制。
- 非 root 运行时，脚本会提示并自动通过 `exec sudo --` 启动底层程序；进程始终保持前台
  运行。
- 网关默认从 Linux 默认路由推断；需要使用其它网关时传入 `--gateway`。

启动前可只读查看将解析出的计划、sysctl 修改、iptables 规则和 nft 规则：

```bash
./ios-proxy-on-linux/start.sh \
  --iface eth0 \
  --phone-ip 198.51.100.23 \
  --config rhodes-posts.json \
  --dry-run
```

`--dry-run` 不修改任何系统状态；非 root 时会跳过 `nft -c` 语法检查。也可单独校验配置：

```bash
./ios-proxy-on-linux/start.sh --validate-config rhodes-posts.json
```

### 常用参数

| 参数 | 说明 |
| --- | --- |
| `--iface <name>` | 通向测试 iPhone 的网络接口（透明模式必填） |
| `--phone-ip <ipv4>` | 仅处理这一台测试 iPhone 的 IPv4 地址（必填） |
| `--gateway <ipv4>` | 真实网关 IPv4；默认从默认路由推断 |
| `--config <path>` | `rhodes-posts.json` 路径，默认解压/仓库根目录的 `rhodes-posts.json` |
| `--targets <host,...>` | 要拦截的 SNI 列表，默认 `ak-webview.hypergryph.com` |
| `--addr <host:port>` | 透明监听地址，默认 `0.0.0.0:8463`；主机部分只能为 `0.0.0.0` 或该网卡 IPv4 |
| `--state-file <path>` | 回滚状态文件，默认 `/run/rhodes-arp-proxy/state.json` |
| `--build` / `--no-build` | 启动前构建 / 明确不构建（互斥；默认直接使用已有二进制） |
| `--dry-run` | 打印解析计划与规则后退出，不修改系统 |
| `--cleanup` | 读取状态文件并恢复上次异常退出留下的改动 |
| `--validate-config <path>` | 只校验配置 JSON，不启动代理，无需 root |
| `--no-arp` | 跳过 ARP 回复与邻居 MAC 解析（用于 netns/预置路由测试；仍会应用 nft 与 sysctl） |
| `--control` | 仅本机测试：发送可解析的自签叶证书，iPhone 会拒绝 |
| `--insecure-upstream` | 仅测试：跳过代理到上游的证书校验 |
| `-h`, `--help` | 显示脚本帮助 |

未列出的参数会原样传给 `rhodes-ios-proxy`。也可在模块目录手动构建并直接运行二进制：

```bash
cd ios-proxy-on-linux
CGO_ENABLED=0 go build -trimpath -o rhodes-ios-proxy .
cd ..
sudo ./ios-proxy-on-linux/rhodes-ios-proxy \
  -iface eth0 \
  -phone-ip 198.51.100.23 \
  -config "$PWD/rhodes-posts.json"
```

## iPhone 侧

1. 不需要在 Wi-Fi 设置中填写代理，也不需要安装描述文件或 CA。
2. 确认 iPhone 已连接实验 Wi-Fi，且没有开启 VPN、iCloud Private Relay 或蜂窝数据接管。
3. 启动游戏并进入动态频道；Linux 终端日志会显示目标 SNI 命中、TLS 握手与改写统计。
4. 验证完成后按 `Ctrl+C` 停止 Linux 端代理。

## 停止、恢复与异常清理

- **正常退出**：在前台终端按 `Ctrl+C`（或发送 `SIGTERM`）。程序会停止 ARP 发送并向测试
  iPhone 发送恢复网关真实 MAC 的 ARP 帧，删除带 `rhodes_arp_proxy` 注释的临时 iptables
  规则，删除独立 nft 表 `ip rhodes_arp`，恢复原先的 sysctl 值，最后删除状态文件。
- **异常退出后清理**：若状态文件或 `rhodes_arp` 表仍存在，再次启动会拒绝继续；运行
  `./ios-proxy-on-linux/start.sh --cleanup`（非 root 会自动 sudo）读取
  `/run/rhodes-arp-proxy/state.json` 完成恢复。若状态文件不存在，只尝试删除本模块拥有的
  `ip rhodes_arp` 表。
- 清理过程中任一步恢复失败时，状态文件会保留，便于排除网卡状态后再次 `--cleanup`；
  不要手工清空整个 nft ruleset 或重启无关网络服务。
- ARP 恢复帧可能被 AP/交换机过滤，或 iPhone 仍暂时缓存旧映射；如退出后手机短暂无法上网，
  等待缓存老化或重新连接实验 Wi-Fi。
- 状态文件目录权限为 `0700`、文件为 `0600`，包含网卡、手机/网关 IPv4 与 MAC 等回滚信息；
  不要提交或公开它。程序不会在日志中输出请求正文、查询参数或认证令牌。

## 工作方式

1. 解析接口与 IPv4 子网，校验手机地址属于该子网且不是本机/网络/广播地址；解析网关与
   手机/网关的真实 MAC（读取 `/proc/net/arp`，必要时触发邻居探测）。
2. 检查无残留状态，用 `nft -c -f -` 校验规则，绑定透明 TCP 监听器并保存回滚状态。
3. 创建独立 nft 表 `ip rhodes_arp`：
   - `prerouting`：仅匹配入接口和指定手机 IPv4 的 TCP/443，重定向到监听端口；
   - `forward`：仅匹配该接口与手机的 UDP/443，执行 `reject` 以促使回退到 TCP；
   - `input`：丢弃从该接口进入、来源不是指定手机却访问监听端口的流量。
4. 若系统存在 `iptables`，仅在 `INPUT` 与 `FORWARD` 顶部插入带 `rhodes_arp_proxy` 注释、
   匹配该接口与手机的临时放行规则，避免主机默认策略丢弃透明代理流量。
5. 备份并设置 `net.ipv4.ip_forward=1`、`net.ipv4.conf.all.send_redirects=0` 与
   `net.ipv4.conf.<iface>.send_redirects=0`，避免发送 ICMP Redirect 让手机绕开 Linux。
6. 每秒向该手机单播一次 ARP Reply，声明真实网关 IPv4 对应 Linux 网卡 MAC；不毒化网关，
   也不针对整个子网发送。
7. 被重定向的连接通过 `SO_ORIGINAL_DST` 还原原始目的 IPv4:443，再读取 TLS ClientHello：
   - SNI 命中目标：复用 `shared/go/iosproxy` 的 witness 叶证书与真实上游证书链完成 TLS，
     按现有 HTTP/1.1 与 `postsrewrite` 规则处理页面、API、资源与合成帖；
   - 其他 SNI 或无 SNI：将已读取的 ClientHello 与后续字节原样转发到原始目的 IPv4:443；
   - 首字节不是 TLS 或 ClientHello 无法解析：同样按原始字节透传。
8. 非目标 IPv4 流量由 Linux 内核转发到真实网关；不劫持 DNS，不修改 QUIC 负载。

## 与 Windows 实现的差异

| 项目 | Windows（`ios-proxy-on-windows`） | Linux（`ios-proxy-on-linux`） |
| --- | --- | --- |
| 接入方式 | PC 作为普通 HTTP `CONNECT` 代理，iPhone 在 Wi-Fi 中手动配置服务器和端口 `8463` | 透明重定向，iPhone 不配置任何代理或 CA |
| 权限与系统改动 | 运行代理本身不需要管理员权限；不改 ARP、路由、nftables 或 sysctl；仅放行防火墙脚本需要管理员 PowerShell | 需要 root；临时修改单个手机的 ARP 映射、添加独立 nft 表与临时 iptables 规则并调整 IPv4 sysctl |
| 网络要求 | PC 与 iPhone 网络互通即可，由手动代理明确指定入口 | Linux 须在同一二层 IPv4 网段；建议有线接入隔离 AP，且关闭 AP 的 IPv6 |
| 启动与管理 | `start.py` 前台运行，`run.ps1`/`stop.ps1` 提供后台与停止，`allow-firewall.ps1` 放行手机网段 | `start.sh` 前台运行、非 root 自动 sudo；`Ctrl+C` 安全恢复，异常退出使用 `start.sh --cleanup` |
| 覆盖范围 | 覆盖经过手动 HTTP 代理的 HTTPS 连接，保留 iOS 对 IPv6 的正常处理 | 只处理指定手机的 IPv4 TCP/443 与 ARP；不实现 IPv6/NDP，必须关闭 AP 的 IPv6 或确认目标无 AAAA |
| Release | 包含在 `ios-cve-proxy.zip` 中，压缩包内目录为 `ios-proxy-on-windows/` | 包含在 `ios-proxy-on-linux.zip` 中，提供 `linux/amd64` 预编译二进制；其它架构可从源码构建 |

两者共用 `shared/go/iosproxy` 与 `shared/go/postsrewrite`，目标设备与合规范围相同：仅限本人
拥有、低于 iOS/iPadOS `18.7.13` 与 `27.3.1` 的未修补测试设备。配置字段与改写行为见
[`../docs/posts-config.md`](../docs/posts-config.md)。

## 已知限制

- 只实现基于 IPv4 ARP 与 TCP/443 的单向透明接入，不处理 IPv6/NDP，也不支持 UDP/443 上的
  QUIC 解密；依赖 AP 禁用 IPv6 或目标无 AAAA 记录。
- 只处理单个显式指定的手机 IPv4，不自动发现或毒化整个子网，也不支持 full-duplex ARP。
- 依赖相同的二层可达性；AP client isolation、交换机 DAI/端口安全或主机防火墙策略可能
  阻断 ARP 或转发。nft 规则与监听器也必须位于同一网络命名空间。
- 需要 `nft`；缺少 `iptables` 时只能跳过其临时放行规则，复杂主机防火墙可能需要在隔离
  实验环境中调整。
- 仅支持前台运行；当前不提供 Linux 后台 PID/服务管理脚本。异常退出后请使用 `--cleanup`。
- Release 预编译包仅提供 `linux/amd64` 二进制；其它 Linux 架构需从源码构建。

## 本地验证

```bash
cd ios-proxy-on-linux
go test ./... -count=1
go vet ./...
```

单元测试使用桩命令和临时目录验证 ARP 帧构造、`SO_ORIGINAL_DST` 解析、SNI 分流、nft 与
iptables 规则生成、状态权限和清理顺序，不会修改宿主机的真实网络状态。真实二层网络测试
应只在隔离 AP/VLAN 上进行，并在退出后核验：`nft list table ip rhodes_arp` 不存在、sysctl
恢复原值、状态文件已删除、监听端口已释放、iPhone 能正常上网。
