#!/usr/bin/env bash
T=$(mktemp -d /tmp/fc.XXXXXX); case "$T" in /tmp/fc.??????) ;; *) echo bad; exit 9;; esac
export HOME="$T/home"; mkdir -p "$HOME" "$T/bin"
for v in $(env | grep -o '^ENVPIN_[A-Z_]*'); do unset $v; done
cp /tmp/fc-envpin "$T/bin/ep"; export PATH="$T/bin:$PATH"
PORT=$((20000 + RANDOM % 15000)); PIDS=""
cl() { for p in $PIDS; do kill "$p" 2>/dev/null; done; sleep 1; case "$T" in /tmp/fc.??????) rm -rf "$T";; esac; }
trap cl EXIT
ep server --port $PORT > "$T/s.out" 2>&1 &
PIDS="$!"
for i in $(seq 1 40); do sleep 0.25; curl -s -o /dev/null http://127.0.0.1:$PORT/api/v1/version && break; done
ADM=$(sed -n 's/^admin_token=//p' "$HOME/.envpin/data/admin-token.txt")
printf '127.0.0.1\n%s\n' $PORT | ep configure >/dev/null 2>&1
ENVPIN_TOKEN=$ADM ep login >/dev/null 2>&1
printf 'p@ss "q" $HOME `id` it'"'"'s-1\n' | ep secrets set HOSTILE >/dev/null
ep secrets set PLAINV pv --plain >/dev/null
DOC=/path/to/envpin/docs/cli.md
BL=$(grep -F 'eval "$(ep shell init bash)"' "$DOC" | head -1); echo "doc bash line: $BL"
ZL=${BL//bash/zsh}
cat > "$T/b.sh" <<B
$BL
type ep | head -1
ep load; echo "load rc=\$?"
echo "PLAINV=\$PLAINV"
[ "\$HOSTILE" = 'p@ss "q" \$HOME \`id\` it'"'"'s-1' ] && echo HOSTILE_ROUNDTRIP_OK || echo "HOSTILE_BAD: \$HOSTILE"
B
cat > "$T/z.sh" <<B
$ZL
whence -w envpin
ep load; echo "load rc=\$?"
echo "PLAINV=\$PLAINV"
[ "\$HOSTILE" = 'p@ss "q" \$HOME \`id\` it'"'"'s-1' ] && echo HOSTILE_ROUNDTRIP_OK || echo "HOSTILE_BAD: \$HOSTILE"
B
echo "== bash"; bash --noprofile --norc "$T/b.sh" 2>&1
echo "== zsh"; if command -v zsh >/dev/null; then zsh -f "$T/z.sh" 2>&1; else echo "zsh NOT AVAILABLE"; fi
echo "== shell init powershell text (for Windows parse)"; ep shell init powershell > /path/to/temp/fc-ps-init.txt 2>/dev/null; wc -c /path/to/temp/fc-ps-init.txt
command -v pwsh || echo "pwsh not in WSL"
