#!/usr/bin/env bash
cd /tmp/qa22r2out
cat -v transcript.txt | head -60
echo ---- datadir; cat datadir.txt
echo ---- server.log; cat server.log
echo ---- tokenfile keys; sed -E 's/(epk_)[A-Za-z0-9_-]+/\1<redacted>/g; s/(assword[^:=]*[:=] *).*/\1<PW>/I' admin-token.copy
echo ---- greps
TOK=$(grep -o 'epk_[A-Za-z0-9_-]*' admin-token.copy | head -1)
PWD_=$(grep -i 'password' admin-token.copy | sed -E 's/.*[:=] *//' | head -1)
echo "tok len ${#TOK} pw len ${#PWD_}"
for f in transcript.txt screen.txt server.log; do
  echo "$f: epk_=$(grep -c 'epk_' $f) tok=$( [ -n "$TOK" ] && grep -cF "$TOK" $f ) pw=$( [ -n "$PWD_" ] && grep -cF "$PWD_" $f ) secret=$(grep -cF 's3cr3t-value-for-demo' $f)"
done
grep -n 'epk_' transcript.txt | cat -v
ls /tmp | grep '^tmp\.' ; echo leftover-check-done