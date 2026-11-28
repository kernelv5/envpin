#!/usr/bin/env bash
# README Quick start + Usage block, literally (bash), plus a few install.md claims. Prompts answered by here-strings; fake clipboard + fake editor.
. "$(dirname "$0")/fa-lib.sh"; fa_init
unset WAYLAND_DISPLAY; export DISPLAY=:fake FAKECLIP="$T/clip"; : > "$FAKECLIP"
printf '#!/bin/sh\ncase " $* " in *" -in "*) cat > "$FAKECLIP";; *" -out "*) cat "$FAKECLIP";; esac\n' > "$T/bin/xclip"; chmod +x "$T/bin/xclip"
printf '#!/bin/sh\nprintf "# runbook\nstep one\n" > "$1"\n' > "$T/bin/fakeed"; chmod +x "$T/bin/fakeed"; export EDITOR=fakeed
cat > "$T/run.sh" <<'R'
set -u
echo "### install.md: show version / load without server or hook"
ep show version; echo "rc=$?"
ep load --tag backend 2>&1 | head -4
PORT=$(( 20000 + RANDOM % 15000 ))
ep server --port $PORT > "$T/s.out" 2>&1 &
SP=$!; echo $SP > "$T/sp"; sleep 3
printf '127.0.0.1\n%s\n' $PORT | ep configure --yes >/dev/null 2>&1   # README: configure --yes
printf '127.0.0.1\n%s\n' $PORT | ep configure > /dev/null 2>&1
TOK=$(sed -n 's/^admin_token=//p' "$HOME/.envpin/data/admin-token.txt")
echo "$TOK" | ep login 2>&1 | tail -2
ep ping | head -1
eval "$(ep shell init bash)"
echo "### README quick start (bash)"
ep secrets set DB_PASSWORD s3cr3t-value --tag backend
ep load --tag backend
echo "DB_PASSWORD=$DB_PASSWORD"
echo "### README usage block"
ep workspace new staging
ep workspace select staging
ep workspace list
ep secrets set API_KEY s3cr3t-value --tag backend --tag stripe --expires 2027-01-31 --desc "Stripe live key"
ep secrets set LOG_LEVEL debug --plain --tag backend
ep secrets set DB_PASSWORD s3cr3t-value --tag backend --tag postgres
ep secrets set API_KEY s3cr3t-value-2 --tag backend --tag stripe
ep secrets get API_KEY
ep secrets history API_KEY
ep secrets rollback API_KEY --version 2
ep show --type secret --tag backend
ep show --search db
ep load --tag backend --tag postgres
ep unload
ep run --tag backend -- sh -c 'echo ran with ${#DB_PASSWORD} chars'
ep security off <<< y 2>&1 | tail -1
ep security on
ep copy API_KEY
echo "clip: [$(cat $FAKECLIP)]"
ep generate --length 40 --symbols
ep generate --save DB_PASSWORD
ep notes add "Prod runbook" --tag ops
printf 'A_ENV=aaaa1111\nB_ENV=bbbb2222\n' > .env
ep import .env --tag imported
ep export --format env -o dev.env <<< y 2>&1 | tail -1
ep user add ai-agent
ep user grant ai-agent staging --read
ep token create --user ai-agent --workspace staging --run-only --ttl 24h --label "claude-code laptop" | sed 's/epk_[A-Za-z0-9_-]*/epk_RED/'
export ENVPIN_BACKUP_PASSPHRASE=a-good-passphrase-1
ep backup -o envpin-backup.etb
ep restore envpin-backup.etb <<< y 2>&1 | tail -2
ep completion bash > "$T/comp.bash"; source "$T/comp.bash" && echo "bash completion sourced OK"
kill $SP
R
cd "$T" && T=$T bash "$T/run.sh" 2>&1
