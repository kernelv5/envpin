#!/usr/bin/env bash
# QA T22: run docs/assets/demo.sh under a pty, record transcript, capture admin token file while the demo runs.
set -u
REPO=/path/to/envpin
OUT=/tmp/qa22r2out; rm -rf $OUT; mkdir -p $OUT
find $REPO -type f -not -path '*/.git/*' -printf '%p %T@ %s\n' 2>/dev/null | sort > $OUT/repo-before.txt
ls /tmp > $OUT/tmp-before.txt
(
  for i in $(seq 1 600); do
    f=$(ls /tmp/tmp.*/home/.envpin/data/admin-token.txt 2>/dev/null | head -1)
    if [ -n "$f" ]; then cp "$f" $OUT/admin-token.copy 2>/dev/null; ls -laR $(dirname "$f") > $OUT/datadir.txt 2>&1; fi
    ls /tmp/tmp.*/home/.envpin/data/* >/dev/null 2>&1 && cat /tmp/tmp.*/server.log > $OUT/server.log 2>/dev/null
    sleep 0.1
  done
) &
WATCH=$!
ENVPIN_BIN=/tmp/envpin-qa22r2 script -qec "stty cols 88 rows 28; bash $REPO/docs/assets/demo.sh" $OUT/transcript.txt > $OUT/screen.txt
echo "exit=$?" > $OUT/exit.txt
kill $WATCH 2>/dev/null
find $REPO -type f -not -path '*/.git/*' -printf '%p %T@ %s\n' 2>/dev/null | sort > $OUT/repo-after.txt
ls /tmp > $OUT/tmp-after.txt