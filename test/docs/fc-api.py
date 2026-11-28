#!/usr/bin/env python3
"""fc: point 1 + 5. usage: python3 -I fc-api.py <base> <admin> <runonly> <normaluser> <narrowed>"""
import json, sys, urllib.request, urllib.error
base, ADM, RO, USR, NAR = sys.argv[1:6]
def call(tok, method, path, body=None):
    h = {"Authorization": "Bearer " + tok} if tok else {}
    d = None
    if body is not None:
        d = json.dumps(body).encode(); h["Content-Type"] = "application/json"
    r = urllib.request.Request(base + path, data=d, headers=h, method=method)
    try:
        x = urllib.request.urlopen(r, timeout=30); return x.status, x.read().decode()
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode()
NEEDLES = ["dbpass-needle-1", "stripe-needle-2", "notebody-needle-3"]
def leak(b): return [n for n in NEEDLES if n in b]
def show(label, tok, method, path, body=None):
    st, b = call(tok, method, path, body)
    print("%-62s -> %s clear=%s" % (label, st, leak(b) or "no"))
    return st, b
W = "/api/v1/workspaces/ai-agent"
print("### run-only token REST")
show("GET /workspaces", RO, "GET", "/api/v1/workspaces")
show("GET items", RO, "GET", W + "/items")
show("GET items?mask=true", RO, "GET", W + "/items?mask=true")
show("GET items/DB_PASSWORD", RO, "GET", W + "/items/DB_PASSWORD")
show("GET items/DB_PASSWORD?mask=true", RO, "GET", W + "/items/DB_PASSWORD?mask=true")
show("GET items/DB_PASSWORD?reveal=true", RO, "GET", W + "/items/DB_PASSWORD?reveal=true")
show("GET items/NOTE1 (note)", RO, "GET", W + "/items/NOTE1")
show("GET versions", RO, "GET", W + "/items/DB_PASSWORD/versions")
show("GET versions?mask=true", RO, "GET", W + "/items/DB_PASSWORD/versions?mask=true")
show("GET export?format=env", RO, "GET", W + "/export?format=env")
show("GET export?format=json", RO, "GET", W + "/export?format=json")
for sh in ("bash", "zsh", "powershell", "json", "dotenv", "env", ""):
    for pu in ("run", "load", ""):
        b = {"workspace": "ai-agent"}
        if sh: b["shell"] = sh
        if pu: b["purpose"] = pu
        show("POST /env shell=%s purpose=%s" % (sh or "-", pu or "-"), RO, "POST", "/api/v1/env", b)
show("POST /env run+json tag=backend", RO, "POST", "/api/v1/env", {"workspace": "ai-agent", "shell": "json", "purpose": "run", "tags": ["backend"]})
show("POST /env run+json other workspace (default)", RO, "POST", "/api/v1/env", {"workspace": "default", "shell": "json", "purpose": "run"})
show("POST /backup", RO, "POST", "/api/v1/backup", {"passphrase": "longpassphrase123"})
show("PUT item (write)", RO, "PUT", W + "/items/X1", {"value": "x", "type": "secret"})
print("### api.md 'Get one item' as ADMIN")
st, b = show("plain GET", ADM, "GET", W + "/items/DB_PASSWORD"); print("   body:", b[:300])
st, b = show("?mask=true", ADM, "GET", W + "/items/DB_PASSWORD?mask=true"); print("   body:", b[:300])
st, b = show("?reveal=true", ADM, "GET", W + "/items/DB_PASSWORD?reveal=true"); print("   body:", b[:300])
st, b = show("?mask=true&reveal=true", ADM, "GET", W + "/items/DB_PASSWORD?mask=true&reveal=true"); print("   body:", b[:300])
st, b = show("?reveal=true&mask=true", ADM, "GET", W + "/items/DB_PASSWORD?reveal=true&mask=true"); print("   body:", b[:300])
st, b = call(ADM, "GET", "/api/v1/audit?action=reveal&limit=50"); 
try:
    ev = json.loads(b); evs = ev.get("events", ev) if isinstance(ev, dict) else ev
    print("audit reveal events:", len(evs), [ (e.get("action"), e.get("key"), e.get("result")) for e in evs][:6])
except Exception as e: print("audit parse", e, b[:200])
st, b = call(ADM, "GET", "/api/v1/audit?limit=50")
try:
    ev = json.loads(b); evs = ev.get("events", ev) if isinstance(ev, dict) else ev
    print("audit actions (all):", [(e.get("action"), e.get("key")) for e in evs][:12])
except Exception as e: print("audit parse", e)
print("### /tokens 'Who' rows")
for label, t in (("admin", ADM), ("normal user", USR), ("narrowed(ws-limited, admin user)", NAR), ("runonly", RO)):
    st, b = call(t, "GET", "/api/v1/tokens")
    n = None
    try:
        j = json.loads(b); l = j.get("tokens", j) if isinstance(j, dict) else j; n = len(l); users = sorted({x.get("user") or x.get("user_name") or x.get("user_id") for x in l})
    except Exception: users = b[:120]
    print("GET /tokens as %-34s -> %s count=%s users=%s" % (label, st, n, users))
for label, t, who in (("admin for self", ADM, None), ("normal user for self", USR, None), ("narrowed", NAR, None), ("runonly", RO, None)):
    st, b = call(t, "POST", "/api/v1/tokens", {"label": "fc-" + label, "run_only": False})
    print("POST /tokens as %-30s -> %s %s" % (label, st, b[:90].replace("epk_", "epk_")[:90] if st != 201 else "(created)"))
