#!/bin/bash
# QA (T11): does load+unload restore a variable the user already had?
Q=/tmp/qa11
export PATH=$Q/bin:$PATH HOME=$Q/lin/home ENVPIN_CONFIG=$Q/lin/server.yaml ENVPIN_CLIENT_CONFIG=$Q/lin/client.yaml
unset ENVPIN_SECURITY ENVPIN_LOADED
eval "$(ep shell init bash)"
export AB_PCT=precious-original
ep -w dev load --tag a --tag b 2>/dev/null
echo "after load AB_PCT length: ${#AB_PCT}"
ep unload 2>/dev/null
echo "AB_PCT after load+unload: ${AB_PCT-<unset>}"
