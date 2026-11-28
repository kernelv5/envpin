#!/usr/bin/env bash
# Removes the one leftover mktemp dir from the interrupted CRLF run (literal path, /tmp only).
D=/tmp/t24lin.UlDJrC
case "$D" in /tmp/t24lin.??????) ;; *) echo refuse; exit 1;; esac
[ -d "$D" ] || { echo "already gone"; exit 0; }
ls -A "$D"
rm -rf /tmp/t24lin.UlDJrC && echo removed
ls -d /tmp/t24lin.* /tmp/t24zsh.* 2>&1
