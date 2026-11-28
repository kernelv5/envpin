"""Source an exported .env with a real shell and compare with the JSON export (Linux/WSL).

usage: source_check.py <shell: bash|zsh|dash|sh> <file.env> <export.json> [--sandbox-dir DIR]
For every secret in the JSON export the shell must assign exactly its value, print nothing on
stderr/stdout (nothing was executed) and create no files in the sandbox dir (cwd).
Exit 1 on any difference.
"""
import json
import os
import subprocess
import sys

shell, envfile, jsonfile = sys.argv[1:4]
want = {}
for i in json.load(open(jsonfile, encoding="utf-8-sig"))["items"]:
    if i.get("type") == "secret":
        want[i["key"]] = i["value"]

sandbox = os.path.dirname(os.path.abspath(envfile))
before = set(os.listdir(sandbox))
# stdout of the sourced file must be empty too: print env after a marker
script = 'set -a; . "$1"; printf "\\n--MARK--\\n"; env -0'
r = subprocess.run(
    ["env", "-i", "PATH=/usr/bin:/bin", shell, "-c", script, "_", os.path.abspath(envfile)],
    capture_output=True,
    cwd=sandbox,
)
out = r.stdout
pre, _, post = out.partition(b"\n--MARK--\n")
bad = 0
if r.returncode != 0:
    print("shell exit", r.returncode)
    bad += 1
if r.stderr.strip():
    print("STDERR (something was executed or failed):", r.stderr.decode(errors="replace")[:400])
    bad += 1
if pre.strip():
    print("STDOUT before env dump (something was executed):", pre.decode(errors="replace")[:400])
    bad += 1
got = {}
for rec in post.split(b"\0"):
    if rec:
        k, _, v = rec.partition(b"=")
        got[k.decode()] = v.decode("utf-8", errors="surrogateescape")
for k, v in want.items():
    if got.get(k, "<MISSING>") != v:
        bad += 1
        print("DIFF", k, "\n  want", repr(v)[:200], "\n  got ", repr(got.get(k, "<MISSING>"))[:200])
after = set(os.listdir(sandbox))
if after != before:
    print("NEW FILES CREATED:", after - before)
    bad += 1
print("%s: %d keys compared, %d problems" % (shell, len(want), bad))
sys.exit(1 if bad else 0)
