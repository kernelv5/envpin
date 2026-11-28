#!/usr/bin/env python3
"""Check every relative link and anchor in the T24 docs, and the issue templates.
usage: python -I links_check.py <repo-root>"""
import os, re, sys
root = sys.argv[1]
files = ["docs/install.md", "docs/cli.md", "docs/api.md", "docs/ai-agents.md", "docs/security.md",
         "CONTRIBUTING.md", "SECURITY.md", "CODE_OF_CONDUCT.md", "README.md", ".github/pull_request_template.md"]
problems = []

def slug(h):
    h = re.sub(r"`", "", h.strip().lower())
    h = re.sub(r"\[([^\]]*)\]\([^)]*\)", r"\1", h)
    h = re.sub(r"[^\w\- ]", "", h, flags=re.U)
    return h.replace(" ", "-")

def anchors(path):
    out, seen = set(), {}
    infence = False
    for line in open(path, encoding="utf-8"):
        if line.startswith("```"): infence = not infence; continue
        if infence: continue
        m = re.match(r"^(#{1,6})\s+(.*?)\s*#*$", line)
        if m:
            s = slug(m.group(2)); n = seen.get(s, 0); seen[s] = n + 1
            out.add(s if n == 0 else "%s-%d" % (s, n))
        for a in re.findall(r'<a (?:name|id)="([^"]+)"', line): out.add(a)
    return out

total = 0
for f in files:
    p = os.path.join(root, f)
    if not os.path.exists(p):
        problems.append("%s: file missing" % f); continue
    txt = open(p, encoding="utf-8").read()
    txt_nofence = re.sub(r"```.*?```", "", txt, flags=re.S)
    for m in re.finditer(r"\]\(([^)\s]+)(?:\s+\"[^\"]*\")?\)", txt_nofence):
        tgt = m.group(1)
        if re.match(r"^(https?:|mailto:)", tgt): continue
        total += 1
        path, _, frag = tgt.partition("#")
        full = p if path == "" else os.path.normpath(os.path.join(os.path.dirname(p), path))
        if not os.path.exists(full):
            problems.append("%s: broken link target %s" % (f, tgt)); continue
        if frag and full.endswith(".md"):
            if frag not in anchors(full):
                problems.append("%s: anchor #%s not found in %s" % (f, frag, os.path.relpath(full, root)))
    # reference-style links
    for m in re.finditer(r"^\[[^\]]+\]:\s*(\S+)", txt, re.M):
        tgt = m.group(1)
        if not re.match(r"^(https?:|mailto:)", tgt):
            total += 1
            if not os.path.exists(os.path.normpath(os.path.join(os.path.dirname(p), tgt.split('#')[0]))):
                problems.append("%s: broken ref link %s" % (f, tgt))
print("relative links checked:", total)

# issue templates
try:
    import yaml
except ImportError:
    yaml = None
tdir = os.path.join(root, ".github", "ISSUE_TEMPLATE")
for name in sorted(os.listdir(tdir)):
    p = os.path.join(tdir, name)
    txt = open(p, encoding="utf-8").read()
    if yaml is None:
        print("(PyYAML not installed: skipping parse of", name, ")"); continue
    try:
        d = yaml.safe_load(txt)
    except Exception as e:
        problems.append("%s: invalid YAML: %s" % (name, e)); continue
    if name == "config.yml":
        print(name, "keys:", list(d)); continue
    for k in ("name", "description", "body"):
        if k not in d: problems.append("%s: missing key %s" % (name, k))
    ids = [b.get("id") for b in d.get("body", []) if b.get("id")]
    if len(ids) != len(set(ids)): problems.append("%s: duplicate ids" % name)
    for b in d.get("body", []):
        if b.get("type") not in ("markdown", "input", "textarea", "dropdown", "checkboxes"):
            problems.append("%s: bad body type %s" % (name, b.get("type")))
        if b.get("type") != "markdown" and "label" not in b.get("attributes", {}):
            problems.append("%s: element without label" % name)
    print(name, "ok: name=%r labels=%r" % (d.get("name"), d.get("labels")))
print("problems:", len(problems))
for x in problems: print(" -", x)
sys.exit(1 if problems else 0)
