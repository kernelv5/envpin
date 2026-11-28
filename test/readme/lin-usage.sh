# sourced by lin-run.sh after quick start (README Usage section, in README order). $ROOT set.
mkdir -p "$ROOT/work"; cd "$ROOT/work"
printf '{"name":"x","scripts":{"test":"echo LOG_LEVEL=$LOG_LEVEL"}}' > package.json
C() { echo ">>> $*"; }
R() { echo "rc=$?"; }
C workspace new; ep workspace new staging; R
ep workspace select staging; R
ep workspace list; R
C set API_KEY; printf 'sk-live-abcdef123456\n' | ep secrets set API_KEY --tag backend --tag stripe --expires 2027-01-31 --desc "Stripe live key"; R
ep secrets set LOG_LEVEL debug --plain --tag backend; R
ep secrets get API_KEY; R
ep secrets get LOG_LEVEL; R
ep secrets history API_KEY; R
C rollback-with-1-version; ep secrets rollback API_KEY --version 2; R
printf 'sk-live-second\n' | ep secrets set API_KEY --tag backend --tag stripe; R
ep secrets rollback API_KEY --version 2; R
ep secrets history API_KEY; R
ep show --type secret --tag backend; R
ep show --search db; R
ep load --tag backend --tag postgres; R
ep load --tag backend; R
echo "LOG_LEVEL=[$LOG_LEVEL] API_KEY=[$API_KEY]"
ep unload; R
echo "LOG_LEVEL=[$LOG_LEVEL] API_KEY=[$API_KEY]"
which npm >/dev/null 2>&1 && { ep run --tag backend -- npm test; R; } || { C "no npm; run sh"; ep run --tag backend -- sh -c 'echo $LOG_LEVEL'; R; }
C security off; echo y | ep security off; R
ep secrets get API_KEY; R
ep security on; R
C copy DB_PASSWORD; ep copy DB_PASSWORD; R
ep copy API_KEY; R
ep generate --length 40 --symbols; R
ep generate --save DB_PASSWORD; R
printf '#!/bin/sh\necho "# runbook" > "$1"\n' > "$ROOT/ed.sh"; chmod +x "$ROOT/ed.sh"
C notes add; EDITOR="$ROOT/ed.sh" ep notes add "Prod runbook" --tag ops; R
printf 'A=1\nB=two words\n# c\nC="q"\n' > .env
ep import .env --tag imported; R
C export; ep export --format env -o dev.env --yes; R; cat dev.env; ls -l dev.env
ep user add ai-agent; R
ep user grant ai-agent staging --read; R
ep token create --user ai-agent --workspace staging --run-only --ttl 24h --label "claude-code laptop" | sed 's/epk_.*/epk_<redacted>/'; R
C backup; printf 'pw-correct-horse\npw-correct-horse\n' | ep backup -o envpin-backup.etb; R
C restore; printf 'pw-correct-horse\ny\n' | ep restore envpin-backup.etb; R