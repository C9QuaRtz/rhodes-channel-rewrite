#!/system/bin/sh
set -u

DIR=/data/local/tmp/rhodes-mitm
CA="$DIR/ca.crt"
HASH_FILE="$DIR/ca-subject-hash"

if [ ! -f "$CA" ]; then
    echo "missing CA certificate: $CA"
    exit 1
fi
if [ ! -f "$HASH_FILE" ]; then
    echo "missing CA metadata: $HASH_FILE"
    exit 1
fi
HASH="$(tr -d '[:space:]' < "$HASH_FILE")"
case "$HASH" in
    [0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]) ;;
    *)
        echo "invalid CA subject hash: $HASH"
        exit 1
        ;;
esac

for base in /apex/com.android.conscrypt/cacerts /system/etc/security/cacerts; do
    if [ -d "$base" ]; then
        target="$base/$HASH.0"
        cp -f "$CA" "$target"
        chown 0:0 "$target"
        chmod 644 "$target"
        chcon u:object_r:system_security_cacerts_file:s0 "$target" 2>/dev/null || true
        echo "installed $target"
    fi
done

pids="1"
for pid in $(ps -A | grep -E 'zygote|webview|com.hypergryph.arknights' | awk '{print $2}'); do
    pids="$pids $pid"
done
for pid in $pids; do
    if [ -e "/proc/$pid/ns/mnt" ]; then
        nsenter --mount=/proc/$pid/ns/mnt -- ls -l "/apex/com.android.conscrypt/cacerts/$HASH.0" 2>/dev/null || true
        nsenter --mount=/proc/$pid/ns/mnt -- ls -l "/system/etc/security/cacerts/$HASH.0" 2>/dev/null || true
    fi
done

exit 0
