#!/usr/bin/env bash
. "$(dirname "$0")/fa-lib.sh"; fa_init
fa_start_server
printf 'tamper-secret-value-1\n' | ep secrets set TMP_A --tag tagvisible >/dev/null 2>&1
printf 'tamper-secret-value-2\n' | ep secrets set TMP_B --tag other >/dev/null 2>&1
kill $SP; wait $SP 2>/dev/null; sleep 1
DB=$HOME/.envpin/data/envpin.db
cp $DB $T/orig.db
echo "### 1. edit clear tag (same length)"
python3 - "$DB" <<'P'
import sys
p=sys.argv[1]; b=open(p,'rb').read(); n=b.count(b'tagvisible'); print('occurrences',n)
open(p,'wb').write(b.replace(b'tagvisible',b'tagvisiblX'))
P
PORT=$(fa_port); ep server --port $PORT > $T/s2.out 2>&1 & SP=$!; PIDS="$PIDS $SP"; sleep 2
printf '127.0.0.1\n%s\n' $PORT | ep configure >/dev/null 2>&1
ep secrets get TMP_A 2>&1; ep security off --yes >/dev/null 2>&1; ep run -- sh -c 'echo A=$TMP_A B=$TMP_B' 2>&1
kill $SP; wait $SP 2>/dev/null; sleep 1
echo "### 2. swap sealed value of TMP_A and TMP_B? (move a record) via same-length key rename TMP_B->TMP_C in file"
cp $T/orig.db $DB
python3 - "$DB" <<'P'
import sys
p=sys.argv[1]; b=open(p,'rb').read(); print('TMP_B occurrences',b.count(b'TMP_B'))
open(p,'wb').write(b.replace(b'TMP_B',b'TMP_C'))
P
ep server --port $PORT > $T/s3.out 2>&1 & SP=$!; PIDS="$PIDS $SP"; sleep 2
ep show 2>&1 | head -5; ep run -- sh -c 'echo A=$TMP_A C=$TMP_C' 2>&1
kill $SP; wait $SP 2>/dev/null; sleep 1
echo "### 3. whole-file replay of older copy is accepted (L2)"
