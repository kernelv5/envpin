#!/usr/bin/env python3
"""Diff the endpoint table of docs/api.md against api/openapi.yaml. usage: python -I api_diff.py docs/api.md api/openapi.yaml"""
import re, sys
doc = open(sys.argv[1], encoding="utf-8").read()
oas = open(sys.argv[2], encoding="utf-8").read()
# openapi: top-level paths
paths = {}
cur = None
inpaths = False
for line in oas.splitlines():
    if line.startswith("paths:"): inpaths = True; continue
    if inpaths and re.match(r"^\S", line): inpaths = False
    if not inpaths: continue
    m = re.match(r"^  (/\S*):\s*$", line)
    if m: cur = m.group(1); paths[cur] = set(); continue
    m = re.match(r"^    (get|put|post|delete|patch|head):\s*$", line)
    if m and cur: paths[cur].add(m.group(1).upper())
oasset = {(m, p) for p, ms in paths.items() for m in ms}
# docs table
docset = set()
for row in re.findall(r"^\| ([A-Z, ]+) \| `(/[^`]*)` \|", doc, re.M):
    meths, p = row
    for m in re.split(r",\s*", meths.strip()):
        full = p if p.startswith("/mcp") else "/api/v1" + p
        docset.add((m, p))
def norm(p): return re.sub(r"\{[^}]+\}", "{}", p)
oasn = {(m, norm(p.replace("/api/v1", "", 1) if p.startswith("/api/v1") else p)) for m, p in oasset}
docn = {(m, norm(p)) for m, p in docset}
print("openapi ops:", len(oasn), "doc ops:", len(docn))
print("in openapi, not in docs/api.md:"); [print("  ", m, p) for m, p in sorted(oasn - docn)]
print("in docs/api.md, not in openapi:"); [print("  ", m, p) for m, p in sorted(docn - oasn)]
# POST /mcp is covered in prose rather than in the table: accept it when the doc states method and path together
import re as _re
mcp_prose = bool(_re.search(r"POST\s+`?/mcp`?|`POST /mcp`", doc))
missing = {x for x in oasn - docn if not (x == ("POST", "/mcp") and mcp_prose)}
extra = docn - oasn
print("POST /mcp in prose:", mcp_prose)
print("PROBLEMS:", len(missing) + len(extra))
sys.exit(1 if (missing or extra) else 0)
