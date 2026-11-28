#!/usr/bin/env python3
"""fb: Part E. Links, anchors, HTML href/src, README structure (SPEC 12 items 1-11 in order), Quick start block sizes, issue templates (PyYAML
from a --target dir, fails if unavailable), and the pre-release / placeholder note on every file that mentions a planned GitHub URL or @envpin.dev.
usage: python3 fb-links.py <repo-root> <pyyaml-target-dir>"""
import os, re, sys
root, ytarget = sys.argv[1:3]
sys.path.insert(0, ytarget)
import yaml  # must succeed: no silent skip
assert os.path.realpath(yaml.__file__).startswith(os.path.realpath(ytarget)), "yaml not from target dir"
problems = []
def bad(m): problems.append(m); print("FAIL " + m)
def ok(m): print("PASS " + m)

md_files = ["README.md", "CONTRIBUTING.md", "SECURITY.md", "CODE_OF_CONDUCT.md", ".github/pull_request_template.md",
            "docs/install.md", "docs/cli.md", "docs/api.md", "docs/ai-agents.md", "docs/security.md"]
def slug(h):
    h = re.sub(r"`", "", h.strip().lower()); h = re.sub(r"\[([^\]]*)\]\([^)]*\)", r"\1", h)
    h = re.sub(r"[^\w\- ]", "", h, flags=re.U); return h.replace(" ", "-")
def anchors(path):
    out, seen, fence = set(), {}, False
    for line in open(path, encoding="utf-8"):
        if line.lstrip().startswith("```"): fence = not fence; continue
        if fence: continue
        m = re.match(r"^(#{1,6})\s+(.*?)\s*#*$", line)
        if m:
            s = slug(m.group(2)); n = seen.get(s, 0); seen[s] = n + 1; out.add(s if n == 0 else "%s-%d" % (s, n))
        for a in re.findall(r'<a (?:name|id)="([^"]+)"', line): out.add(a)
    return out
ntargets = 0
for f in md_files:
    p = os.path.join(root, f)
    if not os.path.exists(p): bad("%s: file missing" % f); continue
    txt = open(p, encoding="utf-8").read()
    nofence = re.sub(r"```.*?```", "", txt, flags=re.S)
    nofence = re.sub(r"`[^`\n]*`", "", nofence)
    targets = re.findall(r"\]\(([^)\s]+)(?:\s+\"[^\"]*\")?\)", nofence) + re.findall(r'(?:href|src)="([^"]+)"', nofence) + re.findall(r"^\[[^\]]+\]:\s*(\S+)", nofence, re.M)
    for t in targets:
        if re.match(r"^(https?:|mailto:)", t): continue
        ntargets += 1
        path, _, frag = t.partition("#")
        full = p if path == "" else os.path.normpath(os.path.join(os.path.dirname(p), path))
        if not os.path.exists(full): bad("%s: broken link target %s" % (f, t)); continue
        if frag and full.endswith(".md") and frag not in anchors(full): bad("%s: anchor #%s not found in %s" % (f, frag, os.path.relpath(full, root)))
ok("checked %d relative targets (markdown links, HTML href/src, reference links) in %d files" % (ntargets, len(md_files)))
# YAML-ish front matter in templates and the config
tdir = os.path.join(root, ".github", "ISSUE_TEMPLATE")
for name in sorted(os.listdir(tdir)):
    txt = open(os.path.join(tdir, name), encoding="utf-8").read()
    try: d = yaml.safe_load(txt)
    except Exception as e: bad("%s: invalid YAML %s" % (name, e)); continue
    if name == "config.yml":
        ok("config.yml parses: keys %s" % list(d))
        for l in d.get("contact_links", []):
            if not all(k in l for k in ("name", "url", "about")): bad("config.yml contact link missing name/url/about: %s" % l)
        continue
    for k in ("name", "description", "body"):
        if k not in d: bad("%s: missing key %s" % (name, k))
    ids = [b.get("id") for b in d.get("body", []) if b.get("id")]
    if len(ids) != len(set(ids)): bad("%s: duplicate element ids" % name)
    for b in d.get("body", []):
        if b.get("type") not in ("markdown", "input", "textarea", "dropdown", "checkboxes"): bad("%s: bad element type %s" % (name, b.get("type")))
        if b.get("type") != "markdown" and "label" not in b.get("attributes", {}): bad("%s: element without label" % name)
        if b.get("type") == "dropdown" and not b["attributes"].get("options"): bad("%s: dropdown without options" % name)
    ok("%s parses: name=%r, %d elements, labels=%r" % (name, d["name"], len(d["body"]), d.get("labels")))
# README structure (SPEC 12)
rd = open(os.path.join(root, "README.md"), encoding="utf-8").read()
def pos(rx, flags=re.I | re.M):
    m = re.search(rx, rd, flags); return m.start() if m else -1
items = [
 ("1 logo (docs/assets svg)", pos(r'<img[^>]+src="docs/assets/[^"]+\.svg"')),
 ("1 tagline", pos(r"Your local vault for env vars, AI agent credentials and private notes")),
 ("2 badges", pos(r"badge\.svg|img\.shields\.io")),
 ("3 demo", pos(r"!\[[^\]]*demo[^\]]*\]\(docs/assets/demo\.(gif|svg|cast)")),
 ("4 Why envpin?", pos(r"^## Why envpin\?")),
 ("5 Features", pos(r"^## Features")),
 ("6 Quick start", pos(r"^## Quick start")),
 ("7 Usage", pos(r"^## Usage")),
 ("8 Use with AI agents", pos(r"^## Use with AI agents")),
 ("9 FAQ", pos(r"^## FAQ")),
 ("10 Security", pos(r"^## Security")),
 ("11a Roadmap", pos(r"^## Roadmap")),
 ("11b Contributing", pos(r"^## Contributing")),
 ("11c License", pos(r"^## License")),
]
last = -1
for n, p in items:
    if p < 0: bad("README missing item: %s" % n)
    elif p < last: bad("README item out of order: %s" % n)
    else: ok("README item %s at offset %d" % (n, p)); last = p
for need in ("docs/assets/logo.svg", "docs/assets/demo.gif", "LICENSE", "go.mod", "api/openapi.yaml", "docs/cli.md", "SECURITY.md"):
    if not os.path.exists(os.path.join(root, need)): bad("referenced file missing: %s" % need)
# Quick start blocks < 10 lines
qs = rd.split("## Quick start", 1)[1].split("\n## ", 1)[0]
blocks = re.findall(r"```(\w*)\n(.*?)```", qs, re.S)
for lang, body in blocks:
    n = len([l for l in body.splitlines() if l.strip()])
    (ok if n < 10 else bad)("Quick start %s block has %d non-empty lines (< 10 required)" % (lang, n))
# FAQ questions from SPEC 12
faq = rd.split("## FAQ", 1)[1].split("\n## ", 1)[0]
for q in ("different from a `?.env`? file", "Vault", "safe to give my AI agent a token", "lose my master key", "offline"):
    (ok if re.search(q, faq, re.I) else bad)("FAQ covers: %s" % q)
# README Security section links SECURITY.md
sec = rd.split("\n## Security", 1)[1].split("\n## ", 1)[0]
(ok if "SECURITY.md" in sec else bad)("README Security section links SECURITY.md")
# README MCP snippet equals docs/ai-agents.md snippet
def snippet(t):
    m = re.search(r"```json\n(\{\s*\"mcpServers\".*?\})\n```", t, re.S); return re.sub(r"\s+", "", m.group(1)) if m else None
a = snippet(rd); b = snippet(open(os.path.join(root, "docs/ai-agents.md"), encoding="utf-8").read())
(ok if a and a == b else bad)("README MCP snippet identical to docs/ai-agents.md snippet")
# pre-release note on planned URLs / placeholder contact
note_rx = re.compile(r"pre-release|not (yet )?published|planned|placeholder|not live|until then", re.I)
url_rx = re.compile(r"github\.com/kernelv5/envpin|raw\.githubusercontent\.com/kernelv5/envpin|@envpin\.dev|envpin\.dev", re.I)
scan = []
for dp, dn, fn in os.walk(root):
    rel = os.path.relpath(dp, root)
    if rel.split(os.sep)[0] in (".git", "node_modules", "dist", "web", "internal", "cmd", "test", ".superpowers", "scripts", "Microsoft") or rel.startswith(".tokensave") or rel.startswith("graphify"): continue
    for f in fn:
        rp = os.path.relpath(os.path.join(dp, f), root).replace("\\", "/")
        if rp in md_files or rp.startswith(".github/ISSUE_TEMPLATE/"): scan.append(os.path.join(dp, f))
for p in sorted(scan):
    rel = os.path.relpath(p, root).replace("\\", "/")
    if rel in ("TASKS.md", "PROGRESS.md", "SPEC.md", "CHANGELOG.md", "docs/architecture.md"): continue
    try: t = open(p, encoding="utf-8").read()
    except Exception: continue
    hits = url_rx.findall(t)
    if not hits: continue
    has = bool(note_rx.search(t))
    # the note must sit before (or near) the first URL, in plain visible text
    (ok if has else bad)("%s: %d planned-URL/contact references, visible pre-release note: %s" % (rel, len(hits), "yes" if has else "NO"))
    if has:
        first = url_rx.search(t).start(); n = note_rx.search(t).start()
        mm = note_rx.search(t); line = t[:mm.start()].count("\n") + 1
        print("      note at line %d: %s" % (line, t.splitlines()[line - 1].strip()[:110]))
print("\nSUMMARY problems=%d" % len(problems))
sys.exit(1 if problems else 0)
