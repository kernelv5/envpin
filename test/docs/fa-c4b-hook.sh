#!/usr/bin/env bash
. "$(dirname "$0")/fa-lib.sh"; fa_init
fa_start_server
cat > "$T/h.sh" <<'H'
eval "$(ep shell init $1)"
ep security off <<< y >"$T/o1" 2>&1; echo "here-string off: $(tail -1 "$T/o1")"; ep security > "$T/o2" 2>&1; cat "$T/o2"
ep security on > "$T/o3" 2>&1; cat "$T/o3"
ep security off --yes > "$T/o4" 2>&1; cat "$T/o4"; ep security >"$T/o5" 2>&1; cat "$T/o5"
ep security on >/dev/null 2>&1
v=$(ep load 2>&1); echo "load in \$(...) output: [$v]"
H
for sh in bash zsh; do echo "== $sh"; T=$T $sh "$T/h.sh" $sh 2>&1; done
