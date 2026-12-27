#!/system/bin/sh
set -u

DIR=/data/local/tmp/rhodes-mitm
LOG="$DIR/proxy.log"
PIDFILE="$DIR/proxy.pid"

if [ -f "$PIDFILE" ]; then
    old_pid="$(cat "$PIDFILE")"
    kill "$old_pid" 2>/dev/null || true
    rm -f "$PIDFILE"
fi
pkill -f "$DIR/rhodes-proxy" 2>/dev/null || true

rm -f "$LOG"
cd "$DIR"
setsid ./rhodes-proxy \
    -listen 127.0.0.1:443 \
    -config "$DIR/posts.json" \
    -cert-dir "$DIR" \
    >>"$LOG" 2>&1 </dev/null &

echo "$!" >"$PIDFILE"
sleep 1
echo "proxy_pid=$(cat "$PIDFILE")"
tail -10 "$LOG"
