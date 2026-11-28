#!/usr/bin/env bash
# removes the one leftover mktemp dir of the interrupted signals run (literal path, /tmp only)
case "/tmp/t24c.8GJTKD" in /tmp/t24c.??????) ;; *) echo refuse; exit 1;; esac
[ -d /tmp/t24c.8GJTKD ] || { echo gone; exit 0; }
ls -A /tmp/t24c.8GJTKD
rm -rf /tmp/t24c.8GJTKD && echo removed
ls -d /tmp/t24* 2>&1
