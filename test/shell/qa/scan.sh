#!/bin/bash
# QA (T11): clear-text scan of the Linux server data dir + logs for values used by the tests.
cd /tmp/qa11/lin || exit 1
for p in pwned plain-a tty-secret-777 prod-value-9 piped-value-1 'a note body' expired-value-zzz; do
  grep -rlF -- "$p" data server.out /tmp/qa11/lin-server*.out 2>/dev/null | sed "s|^|FOUND $p in |"
done
echo "scan done"
ls -la data
find home cfg -type f 2>/dev/null
