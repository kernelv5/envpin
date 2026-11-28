#!/usr/bin/env bash
# copy claims with a FAKE clipboard (xclip stub first on PATH; real clipboard untouched)
. "$(dirname "$0")/fa-lib.sh"; fa_init
unset WAYLAND_DISPLAY; export DISPLAY=:fake
export FAKECLIP="$T/clip"; : > "$FAKECLIP"
cat > "$T/bin/xclip" <<'X'
#!/bin/sh
case " $* " in *" -in "*) cat > "$FAKECLIP";; *" -out "*) cat "$FAKECLIP";; esac
X
chmod +x "$T/bin/xclip"
command -v xclip
fa_start_server
printf 'clipval-abcdefghij-1\n' | ep secrets set CP >/dev/null 2>&1
ep copy CP; echo "rc=$?  clipboard now: [$(cat $FAKECLIP)]"
echo "masking on during copy: $(ep security 2>&1)"
sleep 10; echo "t+10s: [$(cat $FAKECLIP)]"
sleep 13; echo "t+23s: [$(cat $FAKECLIP)]"
echo "--- changed clipboard before 20s: must not be cleared"
ep copy CP; sleep 3; printf 'user-copied-other' > "$FAKECLIP"; sleep 20; echo "after: [$(cat $FAKECLIP)]"
echo "--- run-only token cannot copy"
ep workspace new w2 >/dev/null; ep user add u >/dev/null; ep user grant u w2 --read >/dev/null
RT=$(ep token create --user u --workspace w2 --run-only 2>&1 | grep -o 'epk_[A-Za-z0-9_-]*'|head -1)
ENVPIN_TOKEN=$RT ENVPIN_WORKSPACE=w2 ep copy CP 2>&1; echo "rc=$?"
