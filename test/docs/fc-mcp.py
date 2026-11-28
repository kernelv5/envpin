#!/usr/bin/env python3
"""fc point 1: MCP tools as run-only token. usage: fc-mcp.py <base> <runonly>"""
import json, re, sys, urllib.request, urllib.error
base, RO = sys.argv[1:3]
NEEDLES = ["dbpass-needle-1", "stripe-needle-2", "notebody-needle-3"]
def rpc(method, params=None):
    body = {"jsonrpc": "2.0", "id": 1, "method": method}
    if params is not None: body["params"] = params
    r = urllib.request.Request(base + "/mcp", data=json.dumps(body).encode(), method="POST",
        headers={"Authorization": "Bearer " + RO, "Content-Type": "application/json", "Accept": "application/json, text/event-stream"})
    try:
        x = urllib.request.urlopen(r, timeout=40); return x.status, x.read().decode()
    except urllib.error.HTTPError as e: return e.code, e.read().decode()
st, b = rpc("initialize", {"protocolVersion": "2025-03-26", "capabilities": {}, "clientInfo": {"name": "fc", "version": "0"}})
print("initialize", st)
st, b = rpc("tools/list"); print("tools/list", st, re.findall(r'"name":"([a-z_]+)"', b))
def t(name, args):
    st, b = rpc("tools/call", {"name": name, "arguments": args})
    lk = [n for n in NEEDLES if n in b]
    print("%-18s %s -> http %s clear=%s :: %s" % (name, json.dumps(args)[:60], st, lk or "no", b[:230].replace("\n", " ")))
t("list_workspaces", {})
t("list_items", {"workspace": "ai-agent"})
t("get_secret", {"workspace": "ai-agent", "key": "DB_PASSWORD"})
t("read_note", {"workspace": "ai-agent", "title": "NOTE1"})
t("run_with_secrets", {"command": "printenv DB_PASSWORD", "workspace": "ai-agent"})
t("run_with_secrets", {"command": "printenv STRIPE_KEY", "workspace": "ai-agent", "tags": ["stripe"]})
