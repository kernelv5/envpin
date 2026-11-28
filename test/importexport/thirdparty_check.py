"""Informational: how python-dotenv and Node's built-in dotenv parser (util.parseEnv) read an
envpin export. usage: thirdparty_check.py <file.env> <export.json>  (needs python-dotenv, node)"""
import json
import subprocess
import sys

envfile, jsonfile = sys.argv[1:3]
want = {i["key"]: i["value"] for i in json.load(open(jsonfile, encoding="utf-8-sig"))["items"] if i["type"] == "secret"}


def report(name, got):
    bad = [k for k, v in want.items() if got.get(k) != v]
    print("%s: %d keys, %d differ (%.1f%%)" % (name, len(want), len(bad), 100.0 * len(bad) / max(1, len(want))))
    for k in bad[:6]:
        print("   ", k, "want", repr(want[k])[:80], "got", repr(got.get(k))[:80])


try:
    import dotenv

    report("python-dotenv", dotenv.dotenv_values(envfile, interpolate=False))
except ImportError:
    print("python-dotenv not installed")

js = "const u=require('util'),fs=require('fs');" \
     "process.stdout.write(JSON.stringify(u.parseEnv(fs.readFileSync(process.argv[1],'utf8'))))"
try:
    out = subprocess.run(["node", "-e", js, envfile], capture_output=True, check=True).stdout
    report("node util.parseEnv", json.loads(out.decode("utf-8")))
except Exception as e:  # noqa: BLE001
    print("node not usable:", e)
