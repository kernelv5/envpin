#!/usr/bin/env python3
"""Walk `ep --help` recursively and list any help text that mentions github/envpin.dev URLs or TODO-like text. usage: python -I help_urls.py <envpin-binary>"""
import os, re, subprocess, sys, tempfile, shutil
binary = sys.argv[1]
tmp = tempfile.mkdtemp(prefix="helpurls-")
env = dict(os.environ, HOME=tmp, USERPROFILE=tmp, APPDATA=tmp, ENVPIN_CONFIG=os.path.join(tmp, "s.yaml"), ENVPIN_CLIENT_CONFIG=os.path.join(tmp, "c.yaml"))
seen = []
def walk(path):
    r = subprocess.run([binary] + path + ["--help"], capture_output=True, text=True, env=env, timeout=30)
    t = r.stdout + r.stderr
    seen.append(" ".join(path) or "(root)")
    for m in re.finditer(r"(?i).*(github\.com|envpin\.dev|todo|fixme|placeholder).*", t):
        print("HIT in 'ep %s': %s" % (" ".join(path), m.group(0).strip()))
    sec = re.search(r"^Available Commands:\n((?:  .*\n|\n)*)", t, re.M)
    if sec:
        for line in sec.group(1).splitlines():
            m = re.match(r"\s+([\w-]+)\s{2,}", line)
            if m and m.group(1) != "help": walk(path + [m.group(1)])
walk([])
print("help texts scanned:", len(seen))
shutil.rmtree(tmp, ignore_errors=True)
