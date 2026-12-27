#!/system/bin/sh
set -u

DIR=/data/local/tmp/rhodes-mitm
ORIGINAL="$DIR/hosts.original"
HOSTS="$DIR/hosts"

if [ ! -f "$ORIGINAL" ]; then
    cp -f /system/etc/hosts "$ORIGINAL"
fi
cp -f "$ORIGINAL" "$HOSTS"
if ! grep -q 'ak-webview.hypergryph.com' "$HOSTS"; then
    printf '\n127.0.0.1 ak-webview.hypergryph.com\n' >>"$HOSTS"
fi
chown 0:0 "$HOSTS"
chmod 644 "$HOSTS"
chcon u:object_r:system_file:s0 "$HOSTS" 2>/dev/null || true

pids=""
for pid in $(ps -A | grep -E 'netd|dnsresolver|zygote|webview|com.hypergryph.arknights' | awk '{print $2}'); do
    pids="$pids $pid"
done
for pid in $pids; do
    if [ -e "/proc/$pid/ns/mnt" ]; then
        if nsenter --mount=/proc/$pid/ns/mnt -- grep -q 'ak-webview.hypergryph.com' /system/etc/hosts 2>/dev/null; then
            continue
        fi
        nsenter --mount=/proc/$pid/ns/mnt -- mount --bind "$HOSTS" /system/etc/hosts 2>/dev/null || true
    fi
done

echo "hosts bind-mounted for ak-webview.hypergryph.com"
