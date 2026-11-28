#!/usr/bin/env bash
. "$(dirname "$0")/fa-lib.sh"; fa_init
D=$(cd "$(dirname "$0")" && pwd)
fa_start_server
python3 "$D/fa-a3-signals.py" "$D/fa-a3-child.py"
