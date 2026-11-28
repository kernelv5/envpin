#!/usr/bin/env bash
. "$(dirname "$0")/fa-lib.sh"
fa_init; fa_start_server
printf 'aaaa1111\n' | ep secrets set EXPK >/dev/null 2>&1
echo "--- stdout only:"; ep export --yes 2>/dev/null | od -c | head -3
echo "--- stderr only:"; ep export --yes 2>&1 >/dev/null
echo "--- json stdout valid?"; ep export --format json --yes 2>/dev/null | python3 -c "import sys,json; json.load(sys.stdin); print('valid json')"
