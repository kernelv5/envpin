#!/usr/bin/env bash
. "$(dirname "$0")/fa-lib.sh"; fa_init
fa_start_server
printf 'valvalval-1\n' | ep secrets set SOMEKEY >/dev/null 2>&1
cat > "$T/h.sh" <<'H'
eval "$(ep shell init bash)"
v=$(ep load); echo "SOMEKEY=[${SOMEKEY-}] captured=[$v]"
v=$(ep security off --yes); echo "state: $(ep security 2>&1)"
ep load | cat; echo "SOMEKEY=[${SOMEKEY-}]"
H
bash "$T/h.sh"
