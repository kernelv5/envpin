#!/usr/bin/env bash
# fb: CONTRIBUTING.md dev-server block (env vars) with the built binary and a random port; layout list vs real directories. usage (WSL): bash fb-lin-contrib.sh <envpin-linux> <repo>
SELF=$(dirname "$(readlink -f "$0")")
. "$SELF/fb-lin-lib.sh" "$1" || exit 9; REPO=$2; [ -n "${T:-}" ] || exit 9; cd "$T" || exit 9
export HOME="$T/home-contrib"; mkdir -p "$HOME"
export TMP_ET=$(mktemp -d)
export ENVPIN_CONFIG="$TMP_ET/envpin-server.yaml" ENVPIN_CLIENT_CONFIG="$TMP_ET/client.yaml"
export ENVPIN_STORAGE_DATA_DIR="$TMP_ET/data" ENVPIN_UNLOCK_KEY_FILE="$TMP_ET/master.key"
P=$((20000 + RANDOM % 15000))
ep server --port $P > "$T/c.out" 2>&1 & PIDS="$PIDS $!"; sleep 3
echo "health: $(curl -s http://127.0.0.1:$P/api/v1/health)"; ls "$TMP_ET" | tr '\n' ' '; echo; ls "$HOME" -A | tr '\n' ' '; echo "(HOME must stay empty: nothing written to the home dir)"
cd /tmp && rm -rf "$TMP_ET"
echo "--- layout list in CONTRIBUTING vs directories"
python3 -I - "$REPO" <<'PY'
import re, sys, os
repo = sys.argv[1]
t = open(os.path.join(repo, "CONTRIBUTING.md"), encoding="utf-8").read()
blk = re.search(r"```text\n(cmd/ep.*?)```", t, re.S).group(1)
miss = [l.split()[0] for l in blk.splitlines() if l.strip() and not os.path.exists(os.path.join(repo, l.split()[0].rstrip("/")))]
print("layout entries:", len(blk.splitlines()), "missing paths:", miss)
mk = open(os.path.join(repo, "Makefile")).read()
for tgt in set(re.findall(r"`make (\w+)`", t)): print("make target", tgt, "exists" if re.search(r"^%s:" % tgt, mk, re.M) else "MISSING")
PY
