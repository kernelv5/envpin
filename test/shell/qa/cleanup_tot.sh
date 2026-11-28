#!/bin/bash
export HOME=/tmp/qa11/lin/home ENVPIN_CONFIG=/tmp/qa11/lin/server.yaml ENVPIN_CLIENT_CONFIG=/tmp/qa11/lin/client.yaml
for i in $(seq 1 30); do /tmp/qa11/bin/ep -w dev secrets delete QA_TOT_$i --yes >/dev/null 2>&1 </dev/null; done
rm -f /tmp/qa11/big.txt
echo "left: $(/tmp/qa11/bin/ep -w dev show --type secret | grep -c QA_)"
