# Windows 本地 HTTPS 重写代理

用于在 Windows 本机游戏容器中改写目标 WebView 页面/API 响应。实现使用独立本地 CA、
Windows `AutoConfigURL` PAC 与 HTTP CONNECT 代理。

> **路径约定**：源码仓库中本模块位于 `windows-proxy/`；Release 压缩包内实际运行文件统一位于
> `runtime/`。下文启动、清理与启动器参数命令按 Release 解压目录书写，从源码仓库运行时请将
> `runtime` 替换为 `windows-proxy`。

## 前置条件

- Windows 10/11 与 PowerShell。
- 启动器需要 Python 3.10+（仅标准库）。
- 启动前准备由 `post-builder` 导出的有效 `rhodes-posts.json`。
- 仅从源码重新构建时需要 Go 1.22+（`GO` 环境变量或 PATH 中的 `go`）。

## 证书生命周期

- 不在仓库或安装包中附带静态 CA、叶证书或私钥。
- 首次运行或证书不满足要求时，由 `windows-proxy.exe -init-certs` 在当前用户目录
  `%LOCALAPPDATA%\rhodes-webview\certs` 生成独立 CA（10 年）与叶证书（180 天）。
- 叶证书带目标 DNS SAN，并在临近过期、主机名变化或与 CA 不匹配时自动更新。
- 私钥文件写入权限为 `0600`，证书、元数据为普通可读文件；可通过 `--cert-dir`
  传给启动器或二进制来改目录。
- CA 默认文件为 `%LOCALAPPDATA%\rhodes-webview\certs\ca.crt`。

## 启动与停止

Release 的 `windows-proxy-amd64-<version>.zip`（`<version>` 为带小写 `v` 前缀的发布版本，
例如 `v1.1.2`）在 `runtime/` 中包含 `windows-proxy.exe`、启动器、证书脚本与模块 README，
包根另有 `post-builder.html`、`docs/posts-config.md`、`docs/troubleshooting.md` 与许可
文件。解压后把 `rhodes-posts.json` 放在解压目录根层并运行：

```powershell
python runtime\start.py
```

启动流程：

1. 默认直接使用已有 `windows-proxy.exe`；`--build` 仅适用于源码仓库。
2. 通过 `-validate-config` 校验配置；缺失或非法时直接退出，不修改系统设置。
3. 初始化本地 CA 与叶证书。
4. 若当前用户/本机根存储尚未信任该 CA，调用 `install-ca.ps1`（UAC）。
5. 备份并替换当前用户的 `AutoConfigURL` 为本地 PAC：
   `http://127.0.0.1:8464/proxy.pac`。
6. 启动代理并等待端口可连接。按 `Ctrl+C` 停止代理并恢复原 PAC。

仅从源码仓库运行或修改代码后需要重新编译时，在仓库根目录使用 `--build`（需要 Go 1.22+）：

```powershell
python windows-proxy\start.py --build
```

`stop.py` 用于启动器异常退出后的恢复：

```powershell
python runtime\stop.py
```

移除已安装的本地 CA：

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File runtime\uninstall-ca.ps1
```

脚本会按证书指纹从 `LocalMachine\Root` 与 `CurrentUser\Root` 移除对应项，不再按通用
名称批量删除。`uninstall-ca.cmd` 是相对应的 UAC 包装入口。

## 启动器参数

```text
python runtime\start.py --config <path>
python runtime\start.py --cert-dir <certificate-directory>
python runtime\start.py --listen 127.0.0.1:8464
python runtime\start.py --no-build  # 兼容旧参数；当前默认直接使用已有可执行文件
python runtime\start.py --no-set-proxy
python runtime\start.py --skip-ca-check   # 仅测试
```

`--build` 仅用于从源码仓库重新构建：在仓库根目录运行
`python windows-proxy\start.py --build`（需要 Go 1.22+）；Release 解压包不含 Go 源码，
直接使用 `runtime\windows-proxy.exe`。

`--no-set-proxy` 不修改 PAC，适合使用 `curl -x` 手动验证本机代理。
不传 `--config` 时默认读取仓库或解压目录根层的 `rhodes-posts.json`。

启动、证书信任、PAC 未刷新或清理问题见
[`../docs/troubleshooting.md`](../docs/troubleshooting.md)。

## 代理行为

- 监听默认地址 `127.0.0.1:8464`，仅接受目标 SNI 的 TLS 解密；其他 SNI 按原始字节隧道转发。
- `GET /proxy.pac` 仅让配置的单个目标主机走本代理，其余主机返回 `DIRECT`。
- `GET /__rhodes/health` 提供本地健康检查。
- 页面、脚本、样式与未改写接口直接转发上游。
- `GET /api/posts` 按配置执行 `insert` / `replace` / `replaceById`，并维护合成帖本地点赞态。
- `GET /api/posts`、`GET /api/categories`、`GET /api/emojis` 强制完整 200 与
  `Cache-Control: no-store, max-age=0`，避免条件请求 304 导致刷新失败。
- `/__rhodes/assets/<hash>.<ext>` 返回配置内嵌的头像和配图。
- 合成帖的 `mark-read` 重写为官方首帖 ID；合成帖 `favorite` 请求在本地响应。
- 配置运行中热加载；错误配置保留上一份有效状态。

## 二进制参数

```text
-listen 127.0.0.1:8464
-targets ak-webview.hypergryph.com   # 当前动态证书仅支持单个目标
-config <path>                       # 可选；默认当前目录 rhodes-posts.json
-cert-dir <certificate-directory>
-init-certs                          # 生成/更新证书后退出
-validate-config rhodes-posts.json   # 校验配置后退出
```

## 本地验证

```powershell
cd windows-proxy
go test ./... -count=1
go vet ./...
go build -trimpath -o windows-proxy.exe .
```

测试会为每个用例在临时目录动态生成 CA 与叶证书，不依赖仓库内静态证书或网络资源。
