#!/usr/bin/env bash
# fb: run the doc/CLI checkers against the Linux binary. usage (WSL): bash fb-lin-checkers.sh <envpin-linux> <repo>
SRC=$1; REPO=$2; D=$(mktemp -d /tmp/fbc.XXXXXX); case "$D" in /tmp/fbc.??????) ;; *) exit 9;; esac
cp "$SRC" "$D/ep"; chmod +x "$D/ep"
python3 -I "$REPO/test/docs/cli_diff.py" "$D/ep" "$REPO/docs/cli.md" | tail -2; echo "cli_diff rc=${PIPESTATUS[0]}"
python3 -I "$REPO/test/docs/fb-helptree.py" "$D/ep" "$REPO/docs/cli.md" "$D/tree.json"; echo "helptree rc=$?"
python3 -I "$REPO/test/docs/help_urls.py" "$D/ep"; echo "help_urls rc=$?"
bash -n "$REPO/scripts/install.sh" && echo install.sh-syntax-ok
cd /tmp && rm -rf "$D"
