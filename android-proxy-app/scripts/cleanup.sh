#!/system/bin/sh
set -u

DIR=/data/local/tmp/rhodes-mitm
HASH_FILE="$DIR/ca-subject-hash"

if [ -f "$DIR/proxy.pid" ]; then
    kill "$(cat "$DIR/proxy.pid")" 2>/dev/null || true
fi
pkill -f "$DIR/rhodes-proxy" 2>/dev/null || true
rm -f "$DIR/proxy.pid"

pids="1"
for pid in $(ps -A | grep -E 'netd|dnsresolver|zygote|webview|com.hypergryph.arknights' | awk '{print $2}'); do
    pids="$pids $pid"
done
for pid in $pids; do
    if [ -e "/proc/$pid/ns/mnt" ]; then
        i=0
        while [ $i -lt 8 ]; do
            if ! nsenter --mount=/proc/$pid/ns/mnt -- grep -q 'ak-webview.hypergryph.com' /system/etc/hosts 2>/dev/null; then
                break
            fi
            if ! nsenter --mount=/proc/$pid/ns/mnt -- umount /system/etc/hosts 2>/dev/null; then
                break
            fi
            i=$((i + 1))
        done
    fi
done

if [ -f "$HASH_FILE" ]; then
    HASH="$(tr -d '[:space:]' < "$HASH_FILE")"
    case "$HASH" in
        [0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f])
            for base in /apex/com.android.conscrypt/cacerts /system/etc/security/cacerts; do
                rm -f "$base/$HASH.0" 2>/dev/null || true
            done
            ;;
    esac
fi
settings put global http_proxy :0 >/dev/null 2>&1 || true

echo "phone proxy stopped, hosts bind-mount removed, and test CA removed"
