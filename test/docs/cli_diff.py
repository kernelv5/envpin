#!/usr/bin/env python3
"""Walk `ep --help` recursively and diff commands/flags/defaults against docs/cli.md.
Usage: python -I cli_diff.py <envpin-binary> <docs/cli.md>
Run with isolated HOME/APPDATA (the script sets temp ones itself)."""
import os, re, subprocess, sys, tempfile

binary, doc = sys.argv[1], sys.argv[2]
tmp = tempfile.mkdtemp(prefix="clidiff-")
env = dict(os.environ, HOME=tmp, USERPROFILE=tmp, APPDATA=tmp,
           ENVPIN_CONFIG=os.path.join(tmp, "s.yaml"), ENVPIN_CLIENT_CONFIG=os.path.join(tmp, "c.yaml"))
for k in list(env):
    if k.startswith("ENVPIN_") and k not in ("ENVPIN_CONFIG", "ENVPIN_CLIENT_CONFIG"):
        del env[k]

def help_of(path):
    r = subprocess.run([binary] + path + ["--help"], capture_output=True, text=True, env=env, timeout=30)
    return r.stdout + r.stderr

cmds = {}   # "a b" -> dict(summary, flags{long:(short,type,default)}, text)
def section(text, name):
    m = re.search(r"^%s:\n((?:  .*\n|\n)*)" % name, text, re.M)
    return m.group(1) if m else ""

def walk(path):
    t = help_of(path)
    flags = {}
    for line in section(t, "Flags").splitlines():
        m = re.match(r"\s+(?:(-\w), )?(--[\w-]+)(?: (\S+))?\s{2,}(.*)", line)
        if m:
            d = re.search(r"\(default ([^)]*)\)", m.group(4))
            flags[m.group(2)] = (m.group(1), m.group(3), d.group(1) if d else None)
    first = t.strip().splitlines()[0] if t.strip() else ""
    cmds[" ".join(path)] = dict(flags=flags, text=t, first=first)
    for line in section(t, "Available Commands").splitlines():
        m = re.match(r"\s+([\w-]+)\s{2,}(.*)", line)
        if m and m.group(1) not in ("help",):
            cmds.setdefault("_sum " + " ".join(path + [m.group(1)]), m.group(2))
            walk(path + [m.group(1)])
walk([])
# group commands documented as one section (e.g. `security on|off|status`): the section lists the union of the subcommands' flags
for _k in [k for k in list(cmds) if k.startswith("security ") and not k.startswith("_sum")]:
    for _f, _v in cmds[_k]["flags"].items():
        if _f not in ("--help",):
            cmds["security"]["flags"].setdefault(_f, _v)

problems = []
txt = open(doc, encoding="utf-8").read()
# doc sections
heads = [(m.start(), m.group(1)) for m in re.finditer(r"^#{2,3} `([^`]+)`", txt, re.M)]
doc_cmds = {}
for i, (pos, h) in enumerate(heads):
    end = heads[i+1][0] if i+1 < len(heads) else len(txt)
    body = txt[pos:end]
    name = re.sub(r"\s*[\[<-].*$", "", h).strip()   # strip args and flags
    name = re.sub(r"^envpin\s*", "", name)
    flags = set()
    for row in re.findall(r"^\|\s*(`-[^|]*)\|", body, re.M):
        flags |= set(re.findall(r"`(-{1,2}[\w-]+)", row))
    defaults = dict((f, d) for f, d in re.findall(r"`(--[\w-]+)[^|]*\|[^|]*\(default `?([^)`]*)", body))
    doc_cmds[name] = (flags, body, defaults)

glob = {"--json", "--workspace", "--verbose", "--help", "-w", "-h"}
real = {k for k in cmds if not k.startswith("_sum")}
for k in sorted(real):
    if k == "":
        continue
    kk = k
    if kk in ("completion",) or True:
        pass
    # leaf-or-group command documented?
    ALIAS = {"secrets load": "load", "secrets unload": "unload"}
    if kk in ALIAS: kk2 = ALIAS[kk]
    elif kk in ("security off", "security on", "security status"): kk2 = "security"
    else: kk2 = kk
    if kk2 != kk:
        if kk2 not in doc_cmds: problems.append("UNDOCUMENTED command: envpin %s (alias of %s)" % (kk, kk2))
        elif kk in ("security off","security on","security status") and kk.split()[1] not in doc_cmds[kk2][1]:
            problems.append("UNDOCUMENTED subcommand %s" % kk)
        continue
    found = kk in doc_cmds
    if not found:
        # allow docs of a group via children only
        kids = [d for d in doc_cmds if d.startswith(kk + " ")]
        if not kids:
            problems.append("UNDOCUMENTED command: envpin %s" % kk)
        continue
    dflags, body, defs = doc_cmds[kk]
    hflags = set()
    for f, (s, ty, d) in cmds[kk]["flags"].items():
        if f in glob: continue
        hflags.add(f)
        if s: hflags.add(s)
        if kk == "server rekey" and f in doc_cmds["server"][0]:
            continue
        if f not in dflags:
            problems.append("FLAG %s in help of 'ep %s' but not in docs/cli.md section" % (f, kk))
        if s and s not in dflags and not (kk == "server rekey"):
            problems.append("SHORT %s of %s in help of 'ep %s' not in docs" % (s, f, kk))
        d = d.strip('"') if d else d
        if d is not None and d not in ("false", "[]", "0s") and not os.path.isabs(d) and "clidiff" not in d:
            if d not in body:
                problems.append("DEFAULT '%s' of %s (ep %s) not documented in its section" % (d, f, kk))
    for f in dflags:
        if f in glob: continue
        if f not in hflags:
            problems.append("FLAG %s documented under 'ep %s' but not in its help" % (f, kk))
for d in sorted(doc_cmds):
    if d and d not in real and not d.startswith("version") and d != "show version":
        problems.append("DOC section for unknown command: envpin %s" % d)

# command summaries: non-empty, no placeholder text, long-help flag check
for k, v in cmds.items():
    if k.startswith("_sum"):
        if not v.strip() or re.search(r"TODO|FIXME|XXX|lorem|TBD|placeholder", v, re.I):
            problems.append("BAD summary for %s: %r" % (k, v))
    elif re.search(r"TODO|FIXME|XXX|lorem|TBD|placeholder", v["text"], re.I):
        problems.append("placeholder text in help of envpin %s" % k)
    elif not v["first"] and k:
        problems.append("empty help for envpin %s" % k)

print("commands walked: %d" % len(real))
for k in sorted(real): print("  ep", k)
print("problems: %d" % len(problems))
for p in problems: print(" -", p)
import shutil; shutil.rmtree(tmp, ignore_errors=True)
sys.exit(1 if problems else 0)
