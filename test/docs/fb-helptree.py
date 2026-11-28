#!/usr/bin/env python3
"""fb: walk every command's --help; dump JSON {cmd: {summary, examples[], flags{}, text}} and run SPEC-6 / default checks.
usage: python -I fb-helptree.py <envpin-binary> <docs/cli.md> <out.json>"""
import json, os, re, subprocess, sys, tempfile, shutil
binary, doc, out = sys.argv[1:4]
tmp = tempfile.mkdtemp(prefix="fbht-")
env = {k: v for k, v in os.environ.items() if not k.startswith("ENVPIN_")}
env.update(HOME=tmp, USERPROFILE=tmp, APPDATA=tmp, ENVPIN_CONFIG=os.path.join(tmp, "s.yaml"), ENVPIN_CLIENT_CONFIG=os.path.join(tmp, "c.yaml"))
def run(args):
    r = subprocess.run([binary] + args, capture_output=True, text=True, env=env, timeout=30, cwd=tmp, stdin=subprocess.DEVNULL)
    return r.returncode, r.stdout + r.stderr
def sect(t, name):
    m = re.search(r"^%s:\n((?:  .*\n|\n)*)" % name, t, re.M); return m.group(1) if m else ""
tree = {}
def walk(path, summary):
    rc, t = run(path + ["--help"])
    ex = []
    for l in sect(t, "Examples").splitlines():
        if l.strip() and not l.strip().startswith("#"): ex.append(l.strip())
    flags = {}
    for l in sect(t, "Flags").splitlines():
        m = re.match(r"\s+(?:(-\w), )?(--[\w-]+)(?: (\S+))?\s{2,}(.*)", l)
        if m:
            d = re.search(r"\(default:? ?([^)]*)\)", m.group(4)); flags[m.group(2)] = dict(short=m.group(1), type=m.group(3), default=d.group(1) if d else None, desc=m.group(4))
    tree[" ".join(path)] = dict(rc=rc, summary=summary, examples=ex, flags=flags, text=t)
    for l in sect(t, "Available Commands").splitlines():
        m = re.match(r"\s+([\w-]+)\s{2,}(.*)", l)
        if m and m.group(1) != "help": walk(path + [m.group(1)], m.group(2))
walk([], "")
json.dump(tree, open(out, "w"), indent=1)
problems = []
for k, v in tree.items():
    if v["rc"] != 0: problems.append("help exit %d for '%s'" % (v["rc"], k))
    if k and not v["summary"].strip(): problems.append("no summary: %s" % k)
    if re.search(r"TODO|FIXME|lorem|TBD", v["text"], re.I): problems.append("placeholder in help: %s" % k)
# SPEC 6 tables: every command must resolve (help exit 0 and not an 'unknown command' message)
spec6 = ["configure", "login", "logout", "ping", "status", "show version", "shell init", "completion",
 "workspace show", "workspace list", "workspace select", "workspace new", "workspace delete",
 "secrets set", "secrets get", "secrets delete", "secrets history", "secrets rollback", "notes add", "notes edit", "show",
 "secrets load", "load", "secrets unload", "unload", "run", "copy", "generate", "import", "export", "backup", "restore",
 "user list", "user add", "user delete", "user grant", "user revoke", "token create", "token list", "token revoke", "security", "server"]
for c in spec6:
    rc, t = run(c.split() + ["--help"])
    if rc != 0 or "unknown command" in t.lower(): problems.append("SPEC 6 command missing: envpin %s" % c)
# SPEC 6 flags, by command
spec_flags = {"secrets set": ["--tag", "--desc", "--expires", "--plain"], "secrets rollback": ["--version"], "show": ["--type", "--tag", "--search"],
 "secrets load": ["--tag"], "run": ["--tag"], "generate": ["--length", "--symbols", "--save"], "import": ["--tag", "--overwrite"],
 "export": ["--format", "--tag", "-o"], "backup": ["-o"], "workspace delete": ["--force"],
 "token create": ["--user", "--workspace", "--read-only", "--run-only", "--ttl", "--label"], "user grant": ["--read", "--read-write"]}
for c, fl in spec_flags.items():
    t = tree.get(c, {}).get("text", "")
    for f in fl:
        if not re.search(r"(^|[\s,])%s\b" % re.escape(f), t, re.M): problems.append("SPEC 6 flag %s missing from 'ep %s --help'" % (f, c))
# global flags on every command (SPEC 6: --json and --workspace everywhere)
for k, v in tree.items():
    for f in ("--json", "--workspace"):
        if f not in v["text"]: problems.append("global flag %s not shown in help of '%s'" % (f, k))
# defaults: doc rows `| `--flag ...` | ... (default X) |` vs help text, per doc section
txt = open(doc, encoding="utf-8").read().replace("\|", "00a6")
heads = [(m.start(), m.group(1)) for m in re.finditer(r"^### `ep ([^`]+)`", txt, re.M)]
ndef = 0
for i, (pos, h) in enumerate(heads):
    body = txt[pos:(heads[i+1][0] if i + 1 < len(heads) else len(txt))]
    name = re.split(r"\s[\[<]", h)[0].strip()
    cand = tree.get(name) or tree.get(name.replace(" ", " "))
    if name == "security": cand = tree.get("security off")
    for fl, dflt in re.findall(r"^\| `(--[\w-]+)[^|]*\|[^|]*\(default `?([^)`]*)`?\)", body, re.M):
        ndef += 1
        if not cand: problems.append("doc default for %s under unknown cmd %s" % (fl, name)); continue
        hf = cand["flags"].get(fl)
        if not hf: problems.append("doc flag %s not in help of %s" % (fl, name)); continue
        hd = hf["default"]
        if hd is None: hd = hf["desc"]
        if dflt.strip('"') not in (hd or "") : problems.append("default mismatch %s %s: doc=%r help=%r" % (name, fl, dflt, hd))
# server table: | `--flag` | config key + env | default |
srv = tree.get("server", {})
for fl, envv, dflt in re.findall(r"^\| `(--[\w-]+)[^|]*\| `[^|]*?(?:`ENVPIN_[A-Z_]+`)? \| ([^|]+) \|$", txt, re.M) if False else []:
    pass
for m in re.finditer(r"^\| `(--[\w-]+)[^|]*\|([^|]*)\|([^|]*)\|$", txt, re.M):
    fl, cfg, dflt = m.group(1), m.group(2), m.group(3).strip()
    if fl not in srv.get("flags", {}) and fl not in ("--help",): 
        if "ENVPIN_" in cfg or "listen." in cfg: problems.append("server doc flag %s not in help" % fl)
        continue
    hf = srv["flags"][fl]; ev = re.findall(r"ENVPIN_[A-Z_]+", cfg)
    ndef += 1
    for e in ev:
        if e not in hf["desc"]: problems.append("server %s: doc env %s not in help (%s)" % (fl, e, hf["desc"]))
    d = dflt.strip("`")
    hd = (hf["default"] or "").strip('"')
    if "`" in d or d.startswith("see ") or d.startswith("empty") or d == "off" or d.startswith("`envpin-server"): continue
    if d != hd and not (d == "false" and hd in ("", "false")): problems.append("server default %s: doc=%r help=%r" % (fl, d, hd))
print("commands walked:", len(tree) - 1, "| doc defaults compared:", ndef)
print("help summaries ok for all:", not any(p.startswith("no summary") for p in problems))
print("commands with Examples:", sum(1 for v in tree.values() if v["examples"]), "| total examples:", sum(len(v["examples"]) for v in tree.values()))
print("PROBLEMS:", len(problems)); [print(" -", p) for p in problems]
shutil.rmtree(tmp, ignore_errors=True)
sys.exit(1 if problems else 0)
