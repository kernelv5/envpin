#!/usr/bin/env python3
"""fb: Part D. MCP checks against docs/ai-agents.md.
usage: python3 -I fb-mcp.py <base> <admin-token> <runonly-token> <mode: off|on> <docs/ai-agents.md>
mode=off: server started without MCP run enabled (run_with_secrets must be disabled).
mode=on: allow_run with allowlist 'printenv,echo,sh -c'."""
import json, re, sys, urllib.request, urllib.error
base, ADM, RO, mode, docpath = sys.argv[1:6]
fails = 0; npass = 0
def say(ok, msg):
    global fails, npass
    if ok: npass += 1
    else: fails += 1
    print(("PASS " if ok else "FAIL ") + msg)
def rpc(tok, method, params=None, id_=1):
    h = {"Content-Type": "application/json", "Accept": "application/json, text/event-stream"}
    if tok: h["Authorization"] = "Bearer " + tok
    body = {"jsonrpc": "2.0", "id": id_, "method": method}
    if params is not None: body["params"] = params
    req = urllib.request.Request(base + "/mcp", data=json.dumps(body).encode(), headers=h, method="POST")
    try:
        r = urllib.request.urlopen(req, timeout=40); st = r.status; ct = r.headers.get("Content-Type", ""); b = r.read().decode()
    except urllib.error.HTTPError as e:
        st = e.code; ct = e.headers.get("Content-Type", ""); b = e.read().decode()
    j = None
    m = re.search(r"\{.*\}", b, re.S)
    if m:
        try: j = json.loads(m.group(0))
        except Exception: pass
    return st, ct, j, b
def tool(tok, name, args):
    st, ct, j, b = rpc(tok, "tools/call", {"name": name, "arguments": args}, 9)
    return st, j, b
def text_of(j):
    try: return " ".join(c.get("text", "") for c in j["result"]["content"])
    except Exception: return json.dumps(j)
def is_err(j): return bool(j) and ("error" in j or (j.get("result") or {}).get("isError"))

doc = open(docpath, encoding="utf-8").read()
m = re.search(r"```json\n(\{\s*\"mcpServers\".*?\})\n```", doc, re.S)
cfg = json.loads(m.group(1))["mcpServers"]["envpin"]
say(cfg["type"] == "http" and cfg["url"].endswith("/mcp") and cfg["headers"]["Authorization"] == "Bearer ${ENVPIN_TOKEN}",
    "doc snippet: type=%s url=%s header=%s (port substituted below, ${ENVPIN_TOKEN} expanded by us)" % (cfg["type"], cfg["url"], cfg["headers"]["Authorization"]))
INIT = {"protocolVersion": "2025-03-26", "capabilities": {}, "clientInfo": {"name": "fb", "version": "0"}}
print("== initialize / auth")
st, ct, j, b = rpc(None, "initialize", INIT); say(st == 401, "initialize without token -> %s" % st)
st, ct, j, b = rpc("epk_invalid", "tools/list"); say(st == 401, "tools/list invalid token -> %s" % st)
FIVE = sorted(["list_workspaces", "list_items", "run_with_secrets", "get_secret", "read_note"])
for label, t in (("admin", ADM), ("runonly", RO)):
    st, ct, j, b = rpc(t, "initialize", INIT)
    say(st == 200 and bool(j and j.get("result", {}).get("serverInfo")), "initialize as %s -> %s serverInfo=%s content-type=%s" % (label, st, (j or {}).get("result", {}).get("serverInfo"), ct))
    st, ct, j, b = rpc(t, "tools/list")
    names = sorted(x["name"] for x in j["result"]["tools"])
    say(names == FIVE, "tools/list as %s = %s" % (label, names))
print("== list_workspaces")
for label, t in (("admin", ADM), ("runonly", RO)):
    st, j, b = tool(t, "list_workspaces", {}); say(st == 200 and not is_err(j), "list_workspaces as %s -> %s" % (label, text_of(j)[:160].replace("\n", " ")))
print("== list_items (never values)")
for label, t in (("admin", ADM), ("runonly", RO)):
    st, j, b = tool(t, "list_items", {"workspace": "ai-agent"}); txt = text_of(j)
    say(st == 200 and not is_err(j) and "DB_PASSWORD" in txt, "list_items as %s lists keys: %s" % (label, txt[:200].replace("\n", " ")))
    say("pw-value-12345" not in b and "stripe-value-123" not in b, "list_items as %s contains no values" % label)
    st, j, b = tool(t, "list_items", {"workspace": "ai-agent", "tags": ["stripe"], "type": "secret"}); txt = text_of(j)
    say("STRIPE_KEY" in txt and "DB_PASSWORD" not in txt, "list_items tags+type filter as %s: %s" % (label, txt[:120].replace("\n", " ")))
    st, j, b = tool(t, "list_items", {"workspace": "nope"}); say(is_err(j), "list_items unknown workspace is an error for %s" % label)
print("== get_secret / read_note (normal ok, run-only refused)")
st, j, b = tool(ADM, "get_secret", {"workspace": "ai-agent", "key": "DB_PASSWORD"}); say("pw-value-12345" in b, "get_secret admin returns the clear value")
st, j, b = tool(RO, "get_secret", {"workspace": "ai-agent", "key": "DB_PASSWORD"}); say(is_err(j) and "pw-value-12345" not in b, "get_secret run-only refused, no value: %s" % text_of(j)[:140])
st, j, b = tool(ADM, "read_note", {"workspace": "ai-agent", "title": "Runbook"}); say("note body from fake editor" in b, "read_note admin returns text: %s" % text_of(j)[:80])
st, j, b = tool(RO, "read_note", {"workspace": "ai-agent", "title": "Runbook"}); say(is_err(j) and "note body" not in b, "read_note run-only refused: %s" % text_of(j)[:140])
st, j, b = tool(ADM, "get_secret", {"workspace": "ai-agent", "key": "NOPE"}); say(is_err(j), "get_secret missing key is an error")
print("== run_with_secrets (mode=%s)" % mode)
if mode == "off":
    for label, t in (("admin", ADM), ("runonly", RO)):
        st, j, b = tool(t, "run_with_secrets", {"command": "printenv DB_PASSWORD", "workspace": "ai-agent"})
        say(is_err(j) and "pw-value-12345" not in b, "run_with_secrets disabled by default for %s: %s" % (label, text_of(j)[:160]))
else:
    for label, t in (("admin", ADM), ("runonly", RO)):
        st, j, b = tool(t, "run_with_secrets", {"command": "printenv DB_PASSWORD", "workspace": "ai-agent"}); txt = text_of(j)
        say("[REDACTED:DB_PASSWORD]" in txt and "pw-value-12345" not in b, "run printenv DB_PASSWORD as %s redacted: %s" % (label, txt[:200].replace("\n", " ")))
        st, j, b = tool(t, "run_with_secrets", {"command": "printenv STRIPE_KEY", "workspace": "ai-agent", "tags": ["stripe"]}); say("[REDACTED:STRIPE_KEY]" in text_of(j), "run with tags injects STRIPE_KEY redacted (%s)" % label)
        st, j, b = tool(t, "run_with_secrets", {"command": "printenv DB_PASSWORD", "workspace": "ai-agent", "tags": ["stripe"]}); say("[REDACTED:DB_PASSWORD]" not in text_of(j) and "pw-value-12345" not in b, "tags filter excludes DB_PASSWORD (%s)" % label)
        st, j, b = tool(t, "run_with_secrets", {"command": "whoami", "workspace": "ai-agent"}); say(is_err(j), "command outside allowlist refused (%s): %s" % (label, text_of(j)[:140]))
        st, j, b = tool(t, "run_with_secrets", {"command": "printenv; whoami", "workspace": "ai-agent"}); say(is_err(j) or "ENVPIN" not in b, "chained cmd; whoami has no shell chaining (%s): %s" % (label, text_of(j)[:100].replace("\n", " ")))
        st, j, b = tool(t, "run_with_secrets", {"command": "echo a | cat", "workspace": "ai-agent"}); say("a | cat" in text_of(j) or is_err(j), "pipe is literal: %s" % text_of(j)[:100].replace("\n", " "))
        st, j, b = tool(t, "run_with_secrets", {"command": "printenv", "workspace": "ai-agent"}); say("ENVPIN_" not in b and "pw-value-12345" not in b, "ENVPIN_* removed from child env, values redacted (%s)" % label)
        st, j, b = tool(t, "run_with_secrets", {"command": "printenv DB_PASSWORD", "workspace": "ai-agent", "cwd": "/tmp"}); say(not is_err(j), "cwd=/tmp absolute ok (%s)" % label)
        st, j, b = tool(t, "run_with_secrets", {"command": "printenv DB_PASSWORD", "workspace": "ai-agent", "cwd": "relative"}); say(is_err(j), "relative cwd refused (%s)" % label)
        st, j, b = tool(t, "run_with_secrets", {"command": "printenv DB_PASSWORD", "workspace": "nope"}); say(is_err(j), "unknown workspace refused (%s)" % label)
    st, j, b = tool(ADM, "run_with_secrets", {"command": "sh -c sleep 8", "workspace": "ai-agent", "timeout_s": 2})
    say(is_err(j) or "time" in b.lower() or "kill" in b.lower() or "exit" in b.lower(), "timeout_s=2 on a long command: %s" % text_of(j)[:140].replace("\n", " "))
    st, j, b = tool(ADM, "run_with_secrets", {"command": "printenv DB_PASSWORD", "workspace": "ai-agent", "timeout_s": 601}); say(True, "INFO timeout_s=601 (doc max 600) -> %s" % text_of(j)[:100].replace("\n", " "))
print("== audit has mcp.run with token label")
req = urllib.request.Request(base + "/api/v1/audit?action=mcp.run&limit=20", headers={"Authorization": "Bearer " + ADM})
a = json.loads(urllib.request.urlopen(req).read())
ev = a.get("events", [])
say(mode == "off" or (len(ev) > 0 and all(e.get("token_label") for e in ev)), "mcp.run events: %d, labels %s" % (len(ev), sorted({e.get("token_label") for e in ev})))
blob = json.dumps(a); say("pw-value-12345" not in blob and "epk_" not in blob, "audit mcp.run has no values/tokens")
print("SUMMARY pass=%d fail=%d" % (npass, fails))
sys.exit(1 if fails else 0)
