#!/usr/bin/env bash
. "$(dirname "$0")/fa-lib.sh"; fa_init
echo "### server install --dry-run (user)"; ep server install --dry-run 2>&1 | sed "s#$HOME#~#g;s#$T#<T>#g" | head -30
echo "### --system dry-run (non-root)"; ep server install --system --dry-run 2>&1 | sed "s#$HOME#~#g;s#$T#<T>#g" | head -12
echo "files created by dry-run: $(ls -A $HOME | tr '\n' ' ')"
