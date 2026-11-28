"""Compare KEY->value maps for ep import/export QA (run under WSL/Linux with bash).

usage:
  compare.py bash <file.env>                  -> prints JSON map as bash `set -a; . file; env` sees it
  compare.py json <export.json>               -> prints JSON map of an envpin JSON export (secrets only)
  compare.py cmp <a.json> <b.json> [--only-keys-of a]  -> exits 1 on difference
  compare.py filter <in.env> <out.env> KEY...  -> copy file minus lines that define KEYs (single-line defs)
"""
import json
import subprocess
import sys

NOISE = {"PWD", "SHLVL", "_", "OLDPWD"}


def bash_map(path):
    out = subprocess.run(
        ["env", "-i", "bash", "-c", 'set -a; . "$1"; env -0', "_", path],
        capture_output=True,
    )
    if out.returncode != 0:
        sys.exit("bash failed: " + out.stderr.decode(errors="replace")[:300])
    m = {}
    for rec in out.stdout.split(b"\0"):
        if not rec:
            continue
        k, _, v = rec.partition(b"=")
        k = k.decode()
        if k in NOISE:
            continue
        m[k] = v.decode("utf-8", errors="surrogateescape")
    return m


def json_map(path):
    with open(path, "rb") as f:
        doc = json.loads(f.read().decode("utf-8-sig"))
    return {i["key"]: i["value"] for i in doc["items"] if i.get("type") == "secret"}


def main():
    cmd = sys.argv[1]
    if cmd == "bash":
        print(json.dumps(bash_map(sys.argv[2])))
    elif cmd == "json":
        print(json.dumps(json_map(sys.argv[2])))
    elif cmd == "filter":
        drop = set(sys.argv[4:])
        keep = []
        for line in open(sys.argv[2], encoding="utf-8").read().split("\n"):
            s = line.strip()
            if s.startswith("export"):
                s = s[6:].strip()
            k = s.split("=", 1)[0].strip()
            if k in drop:
                continue
            keep.append(line)
        open(sys.argv[3], "w", encoding="utf-8", newline="").write("\n".join(keep))
    elif cmd == "cmp":
        a = json.load(open(sys.argv[2], encoding="utf-8"))
        b = json.load(open(sys.argv[3], encoding="utf-8"))
        if "--only-keys-of" in sys.argv:
            b = {k: v for k, v in b.items() if k in a}
        bad = 0
        for k in sorted(set(a) | set(b)):
            if a.get(k, "<MISSING>") != b.get(k, "<MISSING>"):
                bad += 1
                print("DIFF %s\n   a=%r\n   b=%r" % (k, a.get(k, "<MISSING>"), b.get(k, "<MISSING>")))
        print("compared %d keys, %d differences" % (len(set(a) | set(b)), bad))
        sys.exit(1 if bad else 0)


main()
