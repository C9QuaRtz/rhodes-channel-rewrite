#!/usr/bin/env bash
# Build and run the Linux transparent iOS research proxy.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(dirname "$HERE")"
BIN="$HERE/rhodes-ios-proxy"
DEFAULT_TARGET="ak-webview.hypergryph.com"

usage() {
    cat <<EOF
用法: ./start.sh [--iface <网卡,...>] [--phone-ip <IPv4,...>] [选项]

无参数启动:
  不传 --iface 时，先列出可用以太网接口并要求在终端多选（不会自动全选）；
  不传 --phone-ip 时，再扫描所选接口的 IPv4 子网并要求多选目标设备/IP。

主要参数:
  --iface <name,...>      通向测试设备的网络接口，可用逗号或空白分隔多个；
                          省略时列出可用接口并要求交互式多选
  --phone-ip <ipv4,...>   可选：显式指定一台或多台目标 IPv4（逗号或空白分隔），
                          跳过扫描与设备选择
  --config <path>         rhodes-posts.json 路径（默认相对项目/解压根目录 rhodes-posts.json）
  --build                 启动前从源码重新构建（需要 Go 1.22+）
  --no-build              明确使用已有可执行文件（默认行为，与 --build 互斥）
  --dry-run               打印解析结果与规则，不修改系统状态
  --cleanup               清理上次异常退出留下的状态
  --no-arp                跳过 ARP 欺骗与 MAC 解析（netns/预置路由测试）
  --control               本机测试：发送可解析叶证书（iPhone 会拒绝）
  --insecure-upstream     仅测试：跳过代理到上游的证书校验
  --gateway <ipv4>        真实网关 IPv4（仅单选一张网卡时可用；默认按各网卡默认路由推断，
                          缺失时交互输入）
  --addr <host:port>      透明监听地址（默认 0.0.0.0:8463；多网卡时只能绑定 0.0.0.0）
  --targets <host,...>    要拦截的 SNI（默认 $DEFAULT_TARGET）
  --state-file <path>     状态文件路径（默认 /run/rhodes-arp-proxy/state.json）
  --validate-config <path> 校验配置 JSON 后退出
  -h, --help              显示此帮助

网卡与目标多选:
  - 省略 --iface 时，只列出已启用、非回环、带 6 字节以太网 MAC 且可自动扫描的接口；
    自动扫描要求该接口恰好有一个 IPv4 地址且掩码长度在 /23 到 /30 之间。
  - 终端要求输入网卡编号（可多选，如 1,3 或 1-3）；留空、输入 q/quit 或 EOF 取消，
    不会自动全选。显式传入多张网卡时使用 --iface eth0,wlan0。
  - 省略 --phone-ip 时，程序逐个扫描所选网卡的 IPv4 子网（读取邻居表并发送 UDP/9 探测），
    合并列出扫描到的设备（带网卡名、IP 与 MAC），再要求输入设备编号（可多选，如 1,3 或
    1-3），不会自动全选；未选择任何设备的网卡会被跳过。
  - 每张所选网卡都必须满足上述自动扫描限制；更大子网、多 IPv4 地址或非交互环境请显式
    传 --phone-ip。同一目标 IP 不能同时出现在多张网卡上。
  - --gateway 只适用于单选一张网卡；多网卡时省略该参数，由程序按各网卡默认路由推断，
    缺失时逐张提示输入。
  - 仅可选择你本人拥有或已获授权的设备。所有被选中的设备都会被透明接管，请勿全选或
    选择无关设备。

非交互环境:
  - 请同时显式传入 --iface <网卡> 与 --phone-ip <IPv4,...>；若所选网卡没有默认网关，
    还需传入 --gateway <IPv4>。

说明:
  - 透明模式需要 root；非 root 运行时会自动通过 sudo 提权。
  - 前台运行，按 Ctrl+C 或发送 SIGTERM 会安全退出并恢复 ARP、防火墙、nft 与 sysctl。
  - 所有未列出的参数会原样传给底层 rhodes-ios-proxy。
EOF
}

resolve_path() {
    local value="$1"
    if [[ "$value" == "~/"* ]]; then
        value="$HOME/${value#\~/}"
    fi
    if [[ "$value" == /* ]]; then
        printf '%s\n' "$value"
    else
        printf '%s\n' "$ROOT/$value"
    fi
}

build_binary() {
    local go_bin="${GO:-$(command -v go || true)}"
    if [[ -z "$go_bin" ]]; then
        echo "错误: --build 需要 Go 1.22+；请安装 Go 或设置 GO 环境变量" >&2
        return 1
    fi
    echo "构建 $BIN ..."
    (
        cd "$HERE"
        CGO_ENABLED=0 "$go_bin" build -trimpath -o "$BIN" .
    )
}

build_requested=0
no_build_requested=0
dry_run=0
cleanup=0
validate_config=0
config_value="rhodes-posts.json"
forward_args=()

while (($# > 0)); do
    case "$1" in
        -h|--help)
            usage
            exit 0
            ;;
        --build|-build)
            build_requested=1
            ;;
        --no-build|-no-build)
            no_build_requested=1
            ;;
        --config|-config)
            if (($# < 2)); then
                echo "错误: $1 需要一个路径参数" >&2
                exit 2
            fi
            config_value="$2"
            shift
            ;;
        --config=*|-config=*)
            config_value="${1#*=}"
            ;;
        --dry-run|-dry-run)
            dry_run=1
            forward_args+=("$1")
            ;;
        --cleanup|-cleanup)
            cleanup=1
            forward_args+=("$1")
            ;;
        --validate-config|-validate-config)
            if (($# < 2)); then
                echo "错误: $1 需要一个路径参数" >&2
                exit 2
            fi
            validate_config=1
            forward_args+=("$1" "$(resolve_path "$2")")
            shift
            ;;
        --validate-config=*|-validate-config=*)
            validate_config=1
            value="${1#*=}"
            forward_args+=("-validate-config" "$(resolve_path "$value")")
            ;;
        *)
            forward_args+=("$1")
            ;;
    esac
    shift
done

if ((build_requested && no_build_requested)); then
    echo "错误: --build 与 --no-build 不能同时使用" >&2
    exit 2
fi

if ((cleanup && dry_run)); then
    echo "错误: --cleanup 与 --dry-run 不能同时使用" >&2
    exit 2
fi

if ((build_requested)); then
    build_binary || exit 1
fi

if [[ ! -f "$BIN" ]]; then
    echo "错误: 找不到 $BIN；请传入 --build（需要 Go 1.22+）或在模块目录运行 go build -o rhodes-ios-proxy ." >&2
    exit 1
fi

final_args=()
if ((!cleanup && !validate_config)); then
    config_path="$(resolve_path "$config_value")"
    if [[ ! -f "$config_path" ]]; then
        echo "错误: 找不到配置 $config_path" >&2
        exit 1
    fi
    final_args+=("-config" "$config_path")
fi
if ((${#forward_args[@]} > 0)); then
    final_args+=("${forward_args[@]}")
fi

cd "$ROOT"

if ((dry_run || validate_config)); then
    exec "$BIN" "${final_args[@]}"
fi

if [[ "$(id -u)" -eq 0 ]]; then
    exec "$BIN" "${final_args[@]}"
fi

if ! command -v sudo >/dev/null 2>&1; then
    echo "错误: 透明模式需要 root（CAP_NET_ADMIN + CAP_NET_RAW）；请以 root 运行或安装 sudo" >&2
    exit 1
fi

echo "透明模式需要 root 权限，正在通过 sudo 启动；按 Ctrl+C 可安全退出并恢复网络。" >&2
exec sudo -- "$BIN" "${final_args[@]}"
