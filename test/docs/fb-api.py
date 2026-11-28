#!/usr/bin/env python3
"""fb: Part C. Live matrix for every row of the docs/api.md endpoint table (auth rule per role) plus the table <-> test coverage check.
usage: python3 -I fb-api.py <base-url http://127.0.0.1:PORT> <admin-token> <web-password> <docs/api.md> <ws-token-file-dir>
Roles: admin, rw (user with read-write on dev), ro (read grant), rotok (read-only token of rw), runonly, dave (no grants), anon.
Prints PASS/FAIL per check; exit 1 if any FAIL."""
import json, re, subprocess, sys, urllib.request, urllib.error

base, admin_tok, webpw, docmd = sys.argv[1:5]
env_clis = sys.argv[5] if len(sys.argv) > 5 else None
fails = 0; npass = 0
def say(ok, msg):
    global fails, npass
    if ok: npass += 1
    else: fails += 1
    print(("PASS " if ok else "FAIL ") + msg)

class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a, **k): return None
opener = urllib.request.build_opener(NoRedirect)
def call(method, path, tok=None, body=None, headers=None, raw=False, ctype="application/json"):
    h = dict(headers or {})
    if tok: h["Authorization"] = "Bearer " + tok
    data = None
    if body is not None:
        data = body if isinstance(body, (bytes, bytearray)) else (body.encode() if isinstance(body, str) else json.dumps(body).encode())
        h.setdefault("Content-Type", ctype)
    req = urllib.request.Request(base + path, data=data, method=method, headers=h)
    try:
        r = opener.open(req, timeout=20); st = r.status; hd = r.headers; b = r.read()
    except urllib.error.HTTPError as e:
        st = e.code; hd = e.headers; b = e.read()
    if raw: return st, hd, b
    try: j = json.loads(b) if b else None
    except Exception: j = None
    return st, hd, j

def cli(*a, inp=None):
    return subprocess.run(["ep"] + list(a), capture_output=True, text=True, input=inp)
def mk_token(user, *flags):
    r = cli("token", "create", "--user", user, "--json", *flags)
    try: return json.loads(r.stdout)["token"]
    except Exception: print("mk_token failed:", r.returncode, r.stdout[:200], r.stderr[:300]); raise

A = admin_tok
# --- fixtures through the API itself
for ws in ("dev", "other"):
    call("POST", "/api/v1/workspaces", A, {"name": ws})
for u, acc in (("alice", "read-write"), ("bob", "read"), ("carol", "read"), ("dave", None)):
    call("POST", "/api/v1/users", A, {"name": u})
    st, _, users = call("GET", "/api/v1/users", A)
    uid = [x["id"] for x in (users if isinstance(users, list) else users.get("users", users)) if x["name"] == u][0]
    globals()["id_" + u] = uid
    if acc: call("POST", "/api/v1/users/%s/grants" % uid, A, {"workspace": "dev", "access": acc})
tok = {"admin": A}
tok["rw"] = mk_token("alice", "-w", "dev")
tok["rotok"] = mk_token("alice", "-w", "dev", "--read-only")
tok["rwfull"] = mk_token("alice")
tok["ro"] = mk_token("bob", "-w", "dev")
tok["runonly"] = mk_token("carol", "-w", "dev", "--run-only")
tok["dave"] = mk_token("dave")
for k in ("DB_PASSWORD", "OLD_KEY", "API_KEY"):
    call("PUT", "/api/v1/workspaces/dev/items/" + k, A, {"value": "value-of-" + k.lower() + "-xyz", "type": "secret", "sensitive": True, "tags": ["backend"]})
call("PUT", "/api/v1/workspaces/dev/items/DB_PASSWORD", A, {"value": "second-db-value-xyz", "type": "secret", "sensitive": True, "tags": ["backend"]})

def expect(label, st, ok_set):
    say(st in ok_set, "%s -> %s (want %s)" % (label, st, sorted(ok_set)))

def deny(label, method, path, role, want, body=None, **kw):
    st, _, _ = call(method, path, tok.get(role) if role != "anon" else None, body, **kw)
    expect("%s as %s" % (label, role), st, want)

def deny_all(label, method, path, spec, body=None, **kw):
    for role, want in spec.items(): deny(label, method, path, role, want, body, **kw)

R = {"admin"}
S_ = lambda *x: set(x)
# --- rows
rows = {}
def row(m, p):
    def deco(f): rows[(m, p)] = f; return f
    return deco

@row("GET", "/health")
def _():
    st, hd, j = call("GET", "/api/v1/health"); expect("GET /health anon", st, {200}); say(j == {"status": "ok"}, "health body %s" % j)
    say("X-Envpin-Version" in hd, "X-Envpin-Version header present")
@row("GET", "/version")
def _():
    st, _, j = call("GET", "/api/v1/version"); expect("GET /version anon", st, {200}); say({"server", "api", "min_cli"} <= set(j or {}), "version has server/api/min_cli: %s" % sorted(j or {}))
@row("GET", "/openapi.yaml")
def _():
    st, hd, b = call("GET", "/api/v1/openapi.yaml", raw=True); expect("GET /openapi.yaml anon", st, {200}); say(b.startswith(b"openapi:") or b"openapi:" in b[:200], "openapi body")
@row("GET", "/ping")
def _():
    deny("GET /ping", "GET", "/api/v1/ping", "anon", {401})
    for r in ("admin", "rw", "ro", "rotok", "runonly", "dave"):
        st, _, j = call("GET", "/api/v1/ping", tok[r]); expect("GET /ping as %s" % r, st, {200})
    st, _, j = call("GET", "/api/v1/ping", A); say({"user", "role"} <= set(j or {}) and any("time" in k for k in j), "ping fields: %s" % sorted(j or {}))
SESSION = {}
@row("POST", "/auth/login")
def _():
    st, hd, j = call("POST", "/api/v1/auth/login", None, {"username": "admin", "password": "wrong-password-xx"}); expect("POST /auth/login wrong password", st, {401})
    st, hd, j = call("POST", "/api/v1/auth/login", None, {"username": "admin", "password": webpw}); expect("POST /auth/login ok (anon)", st, {200})
    sc = hd.get("Set-Cookie", ""); say("envpin_session=" in sc and "HttpOnly" in sc and "SameSite=Strict" in sc, "cookie attrs: %s" % re.sub(r"=[^;]+", "=<v>", sc, count=1))
    say(bool(j and j.get("csrf_token")), "login response has csrf_token")
    SESSION["cookie"] = sc.split(";")[0]; SESSION["csrf"] = j["csrf_token"]
@row("GET", "/auth/session")
def _():
    deny("GET /auth/session", "GET", "/api/v1/auth/session", "anon", {401})
    deny("GET /auth/session", "GET", "/api/v1/auth/session", "admin", {403})
    st, _, j = call("GET", "/api/v1/auth/session", None, headers={"Cookie": SESSION["cookie"]}); expect("GET /auth/session with cookie", st, {200})
    say(bool(j and j.get("csrf_token")), "session fields: %s" % sorted(j or {}))
@row("POST", "/auth/logout")
def _():
    deny("POST /auth/logout", "POST", "/api/v1/auth/logout", "admin", {403})
    st, _, _ = call("POST", "/api/v1/auth/logout", None, headers={"Cookie": SESSION["cookie"]}); expect("POST /auth/logout cookie w/o CSRF", st, {403})
    st, _, _ = call("POST", "/api/v1/auth/logout", None, headers={"Cookie": SESSION["cookie"], "X-CSRF-Token": SESSION["csrf"]}); expect("POST /auth/logout cookie+CSRF", st, {200, 204})
    st, _, _ = call("GET", "/api/v1/auth/session", None, headers={"Cookie": SESSION["cookie"]}); expect("session after logout", st, {401})
@row("GET", "/workspaces")
def _():
    deny("GET /workspaces", "GET", "/api/v1/workspaces", "anon", {401})
    st, _, j = call("GET", "/api/v1/workspaces", tok["dave"]); expect("GET /workspaces as dave", st, {200})
    names = [w["name"] for w in (j if isinstance(j, list) else j.get("workspaces", []))]; say("dev" not in names and "other" not in names, "dave sees only visible workspaces: %s" % names)
    st, _, j = call("GET", "/api/v1/workspaces", tok["rw"]); names = [w["name"] for w in (j if isinstance(j, list) else j.get("workspaces", []))]; say(names == ["dev"], "rw (token limited to dev) sees %s" % names)
@row("POST", "/workspaces")
def _():
    for r in ("anon", "rw", "ro", "runonly", "dave"): deny("POST /workspaces", "POST", "/api/v1/workspaces", r, {401} if r == "anon" else {403}, {"name": "zz1"})
    st, _, _ = call("POST", "/api/v1/workspaces", A, {"name": "zz1"}); expect("POST /workspaces admin", st, {200, 201})
    st, _, _ = call("POST", "/api/v1/workspaces", A, {"name": "zz1"}); expect("POST /workspaces duplicate", st, {409})
@row("DELETE", "/workspaces/{ws}")
def _():
    call("PUT", "/api/v1/workspaces/zz1/items/K1", A, {"value": "abcdefghijkl", "type": "secret", "sensitive": True})
    for r in ("anon", "rw", "dave"): deny("DELETE /workspaces/zz1", "DELETE", "/api/v1/workspaces/zz1", r, {401} if r == "anon" else {403, 404})
    st, _, _ = call("DELETE", "/api/v1/workspaces/zz1", A); expect("DELETE non-empty ws without force", st, {409, 400})
    st, _, _ = call("DELETE", "/api/v1/workspaces/zz1?force=true", A); expect("DELETE ws ?force=true", st, {200, 204})
    st, _, _ = call("DELETE", "/api/v1/workspaces/default", A); expect("DELETE default ws refused", st, {400, 403, 409})
@row("GET", "/workspaces/{ws}/items")
def _():
    deny_all("GET items", "GET", "/api/v1/workspaces/dev/items", {"anon": {401}, "runonly": {403}, "dave": {404}, "ro": {200}, "rotok": {200}, "rw": {200}, "admin": {200}})
    st, _, j = call("GET", "/api/v1/workspaces/dev/items?tag=backend&tag=nope&type=secret&mask=true", A); say(st == 200 and (j.get("items") if isinstance(j, dict) else j) in ([], None), "tags AND returns none for tag=backend&tag=nope")
    st, _, j = call("GET", "/api/v1/workspaces/dev/items?tag=backend&type=secret&mask=true", A); items = j.get("items") if isinstance(j, dict) else j
    say(st == 200 and len(items) == 3 and all("********" in x["value"] for x in items), "mask=true masks all %d values" % len(items))
    st, _, j = call("GET", "/api/v1/workspaces/dev/items?search=db", A); items = j.get("items") if isinstance(j, dict) else j; say(len(items) == 1, "search=db matches 1 item (key only)")
    deny("GET items mask=true", "GET", "/api/v1/workspaces/dev/items?mask=true", "runonly", {403})
@row("GET", "/workspaces/{ws}/items/{key}")
def _():
    deny_all("GET item", "GET", "/api/v1/workspaces/dev/items/DB_PASSWORD", {"anon": {401}, "runonly": {403}, "dave": {404}, "ro": {200}, "rotok": {200}, "rw": {200}, "admin": {200}})
    st, _, j = call("GET", "/api/v1/workspaces/dev/items/DB_PASSWORD", A); say("second-db-value-xyz" in json.dumps(j), "INFO default GET (no mask/reveal) returns the clear value for a read token (openapi: 'with its value'; api.md does not say so)")
    st, _, j = call("GET", "/api/v1/workspaces/dev/items/DB_PASSWORD?reveal=true", A); say("second-db-value-xyz" in json.dumps(j), "reveal=true returns clear value")
    deny("GET item reveal", "GET", "/api/v1/workspaces/dev/items/DB_PASSWORD?reveal=true", "runonly", {403})
    st, _, _ = call("GET", "/api/v1/workspaces/dev/items/NOPE", A); expect("GET missing item", st, {404})
@row("PUT", "/workspaces/{ws}/items/{key}")
def _():
    body = {"value": "s3cr3t-value", "type": "secret", "sensitive": True, "tags": ["backend", "postgres"], "description": "Main Postgres"}
    for r, w in {"anon": {401}, "runonly": {403}, "ro": {403}, "rotok": {403}, "dave": {404}}.items(): deny("PUT item", "PUT", "/api/v1/workspaces/dev/items/NEWK", r, w, body)
    st, _, _ = call("PUT", "/api/v1/workspaces/dev/items/NEWK", tok["rw"], body); expect("PUT item create as rw (doc: 201)", st, {201})
    st, _, _ = call("PUT", "/api/v1/workspaces/dev/items/NEWK", tok["rw"], body); expect("PUT item update as rw (doc: 200)", st, {200})
    st, _, _ = call("PUT", "/api/v1/workspaces/dev/items/bad%20key", A, body); expect("PUT invalid key", st, {400})
@row("GET", "/workspaces/{ws}/items/{key}/versions")
def _():
    deny_all("GET versions", "GET", "/api/v1/workspaces/dev/items/DB_PASSWORD/versions", {"anon": {401}, "runonly": {403}, "dave": {404}, "ro": {200}, "admin": {200}})
    st, _, j = call("GET", "/api/v1/workspaces/dev/items/DB_PASSWORD/versions?mask=true", A); say(st == 200 and "second-db" not in json.dumps(j), "versions?mask=true masked")
@row("POST", "/workspaces/{ws}/items/{key}/rollback")
def _():
    p = "/api/v1/workspaces/dev/items/DB_PASSWORD/rollback"
    deny_all("POST rollback", "POST", p, {"anon": {401}, "runonly": {403}, "ro": {403}, "rotok": {403}, "dave": {404}}, {"version": 1})
    st, _, _ = call("POST", p, tok["rw"], {"version": 1}); expect("POST rollback as rw", st, {200})
    st, _, _ = call("POST", p, A, {"version": 99}); expect("POST rollback missing version", st, {404, 400})
@row("DELETE", "/workspaces/{ws}/items/{key}")
def _():
    p = "/api/v1/workspaces/dev/items/OLD_KEY"
    deny_all("DELETE item", "DELETE", p, {"anon": {401}, "runonly": {403}, "ro": {403}, "rotok": {403}, "dave": {404}})
    st, _, _ = call("DELETE", p, tok["rw"]); expect("DELETE item as rw", st, {200, 204})
    st, _, _ = call("DELETE", p, tok["rw"]); expect("DELETE item again", st, {404})
@row("POST", "/workspaces/{ws}/import")
def _():
    p = "/api/v1/workspaces/dev/import?tag=imported&overwrite=true"
    for r, w in {"anon": {401}, "runonly": {403}, "ro": {403}, "rotok": {403}, "dave": {404}}.items(): deny("POST import", "POST", p, r, w, b"IMP_A=abcdefgh123\n", ctype="text/plain")
    st, _, j = call("POST", p, tok["rw"], b"IMP_A=abcdefgh123\n", ctype="text/plain"); expect("POST import .env as rw", st, {200, 201})
@row("GET", "/workspaces/{ws}/export")
def _():
    p = "/api/v1/workspaces/dev/export?format=env"
    deny_all("GET export", "GET", p, {"anon": {401}, "runonly": {403}, "dave": {404}, "ro": {200}, "rotok": {200}, "admin": {200}})
    st, _, b = call("GET", p, A, raw=True); say(b"DB_PASSWORD=" in b, "export?format=env body has KEY=value lines")
@row("POST", "/env")
def _():
    run = {"workspace": "dev", "tags": ["backend"], "shell": "json", "purpose": "run"}
    deny("POST /env", "POST", "/api/v1/env", "anon", {401}, run)
    st, _, j = call("POST", "/api/v1/env", tok["runonly"], run); expect("POST /env run+json as runonly", st, {200}); say("vars" in (j or {}), "response has vars list")
    st, _, j = call("POST", "/api/v1/env", tok["runonly"], dict(run, shell="bash")); expect("POST /env bash as runonly", st, {403})
    st, _, j = call("POST", "/api/v1/env", tok["runonly"], dict(run, purpose="load")); expect("POST /env purpose=load as runonly", st, {403})
    st, _, j = call("POST", "/api/v1/env", tok["ro"], dict(run, shell="bash", purpose="load")); expect("POST /env bash as ro", st, {200}); say("script" in (j or {}), "bash response has script field")
    deny("POST /env", "POST", "/api/v1/env", "dave", {404, 403}, run)
@row("GET", "/users")
def _():
    deny_all("GET /users", "GET", "/api/v1/users", {"anon": {401}, "rw": {403}, "ro": {403}, "runonly": {403}, "admin": {200}})
@row("POST", "/users")
def _():
    deny_all("POST /users", "POST", "/api/v1/users", {"anon": {401}, "rw": {403}, "runonly": {403}}, {"name": "eve"})
    st, _, _ = call("POST", "/api/v1/users", A, {"name": "eve"}); expect("POST /users admin", st, {200, 201})
    st, _, _ = call("POST", "/api/v1/users", A, {"name": "eve"}); expect("POST /users duplicate", st, {409})
def uid_of(n):
    st, _, users = call("GET", "/api/v1/users", A); return [x["id"] for x in (users if isinstance(users, list) else users.get("users"))if x["name"] == n][0]
@row("POST", "/users/{id}/password")
def _():
    p = "/api/v1/users/%s/password" % uid_of("eve")
    deny_all("POST password", "POST", p, {"anon": {401}, "rw": {403}, "runonly": {403}}, {"password": "eve-password-12345"})
    st, _, _ = call("POST", p, A, {"password": "eve-password-12345"}); expect("POST password admin", st, {200, 204})
@row("GET", "/users/{id}/grants")
def _():
    p = "/api/v1/users/%s/grants" % id_alice
    deny_all("GET grants", "GET", p, {"anon": {401}, "rw": {403}, "runonly": {403}, "admin": {200}})
@row("POST", "/users/{id}/grants")
def _():
    p = "/api/v1/users/%s/grants" % uid_of("eve")
    deny_all("POST grants", "POST", p, {"anon": {401}, "rw": {403}, "runonly": {403}}, {"workspace": "other", "access": "read"})
    st, _, _ = call("POST", p, A, {"workspace": "other", "access": "read"}); expect("POST grants admin", st, {200, 201, 204})
    st, _, _ = call("POST", p, A, {"workspace": "other", "access": "bogus"}); expect("POST grants bad access", st, {400})
@row("DELETE", "/users/{id}/grants/{ws}")
def _():
    p = "/api/v1/users/%s/grants/other" % uid_of("eve")
    deny_all("DELETE grant", "DELETE", p, {"anon": {401}, "rw": {403}, "runonly": {403}})
    st, _, _ = call("DELETE", p, A); expect("DELETE grant admin", st, {200, 204})
@row("DELETE", "/users/{id}")
def _():
    p = "/api/v1/users/%s" % uid_of("eve")
    deny_all("DELETE user", "DELETE", p, {"anon": {401}, "rw": {403}, "runonly": {403}})
    st, _, _ = call("DELETE", p, A); expect("DELETE user admin", st, {200, 204})
@row("GET", "/tokens")
def _():
    deny("GET /tokens", "GET", "/api/v1/tokens", "anon", {401})
    st, _, j = call("GET", "/api/v1/tokens", A); alln = len(j if isinstance(j, list) else j.get("tokens"))
    st, _, j = call("GET", "/api/v1/tokens", tok["rwfull"]); lst = j if isinstance(j, list) else j.get("tokens"); expect("GET /tokens as un-narrowed user token", st, {200})
    say(len(lst) < alln and all(x["user"] == "alice" for x in lst), "non-admin sees only own tokens (%d of %d)" % (len(lst), alln))
    say(all("token" not in x for x in lst), "list never shows token values")
    st, _, j = call("GET", "/api/v1/tokens", tok["rw"]); say(st == 403, "NIT-CHECK narrowed token GET /tokens -> %s (openapi says 403; api.md does not say so)" % st)
@row("POST", "/tokens")
def _():
    body = {"user": "ai-agent", "workspaces": ["dev"], "run_only": True, "ttl": "24h", "label": "claude-code laptop"}
    call("POST", "/api/v1/users", A, {"name": "ai-agent"})
    deny("POST /tokens", "POST", "/api/v1/tokens", "anon", {401}, body)
    st, _, j = call("POST", "/api/v1/tokens", A, body); expect("POST /tokens (doc example) admin", st, {200, 201}); say(bool(j and str(j.get("token", "")).startswith("epk_")), "response has token field epk_...")
    TOK_ID.append(j["id"])
    st, _, j = call("POST", "/api/v1/tokens", tok["rwfull"], {"user": "bob", "label": "x"}); expect("non-admin creating a token for another user", st, {403})
    st, _, j = call("POST", "/api/v1/tokens", tok["rwfull"], {"label": "mine"}); expect("non-admin creating own token", st, {200, 201})
    OWN.append(j["id"])
    st, _, j = call("POST", "/api/v1/tokens", tok["rotok"], {"label": "mine2"}); say(st == 403, "narrowed/read-only token creating a token -> %s" % st)
TOK_ID = []; OWN = []
@row("DELETE", "/tokens/{id}")
def _():
    deny("DELETE /tokens/{id}", "DELETE", "/api/v1/tokens/" + TOK_ID[0], "anon", {401})
    deny("DELETE other's token as rwfull", "DELETE", "/api/v1/tokens/" + TOK_ID[0], "rwfull", {403, 404})
    st, _, _ = call("DELETE", "/api/v1/tokens/" + OWN[0], tok["rwfull"]); expect("DELETE own token", st, {200, 204})
    st, _, _ = call("DELETE", "/api/v1/tokens/" + TOK_ID[0], A); expect("DELETE token admin", st, {200, 204})
    st, _, _ = call("DELETE", "/api/v1/tokens/tok_...", A); expect("DELETE tok_... (doc placeholder)", st, {404})
@row("GET, PUT", "/settings")
def _():
    deny_all("GET /settings", "GET", "/api/v1/settings", {"anon": {401}, "rw": {403}, "runonly": {403}, "admin": {200}})
    deny_all("PUT /settings", "PUT", "/api/v1/settings", {"anon": {401}, "rw": {403}}, {"ui_idle_timeout": "15m"})
    st, _, _ = call("PUT", "/api/v1/settings", A, {"ui_idle_timeout": "15m"}); expect("PUT /settings admin", st, {200, 204})
@row("GET", "/server")
def _():
    deny_all("GET /server", "GET", "/api/v1/server", {"anon": {401}, "rw": {403}, "runonly": {403}, "admin": {200}})
@row("GET", "/audit")
def _():
    deny_all("GET /audit", "GET", "/api/v1/audit", {"anon": {401}, "rw": {403}, "runonly": {403}, "admin": {200}})
    st, _, j = call("GET", "/api/v1/audit?action=read&result=ok&limit=50", A); expect("audit doc example 1", st, {200})
    st, _, j = call("GET", "/api/v1/audit?user=ai-agent&since=2026-11-25T00:00:00Z", A); expect("audit doc example 2", st, {200})
    st, _, j = call("GET", "/api/v1/audit?limit=5000", A); expect("audit limit above 1000 lowered", st, {200})
    for v in ("0", "-1", "abc"): deny("audit limit=" + v, "GET", "/api/v1/audit?limit=" + v, "admin", {400})
    st, _, j = call("GET", "/api/v1/audit?limit=1000", A); blob = json.dumps(j)
    say("epk_" not in blob and "value-of-" not in blob and "second-db-value" not in blob and "s3cr3t-value" not in blob, "audit log holds no tokens or values")
@row("POST", "/backup")
def _():
    deny_all("POST /backup", "POST", "/api/v1/backup", {"anon": {401}, "rw": {403}, "runonly": {403}}, {"passphrase": "fbpass-12345"})
    st, _, b = call("POST", "/api/v1/backup", A, {"passphrase": "fbpass-12345"}, raw=True); expect("POST /backup admin", st, {200}); BK.append(b)
    say(b"value-of-" not in b[0:] and b"second-db-value" not in b and b"DB_PASSWORD" not in b, "backup file holds no clear text key/value (%d bytes)" % len(b))
    st, _, _ = call("POST", "/api/v1/backup", A, {"passphrase": " short"}); expect("backup bad passphrase", st, {400})
BK = []
@row("POST", "/restore")
def _():
    h = {"X-Backup-Passphrase": "fbpass-12345"}
    for r, w in {"anon": {401}, "rw": {403}, "runonly": {403}}.items(): deny("POST /restore", "POST", "/api/v1/restore", r, w, BK[0], headers=h, ctype="application/octet-stream")
    st, _, _ = call("POST", "/api/v1/restore", A, BK[0], headers={"X-Backup-Passphrase": "wrong-passphrase-1"}, ctype="application/octet-stream"); expect("POST /restore wrong passphrase (doc: 400)", st, {400})
    st, _, _ = call("POST", "/api/v1/restore", A, BK[0], headers=h, ctype="application/octet-stream"); expect("POST /restore admin", st, {200, 204})

# --- doc table rows
doc = open(docmd, encoding="utf-8").read()
sect = doc.split("## Endpoints", 1)[1].split("## Examples", 1)[0]
doc_rows = re.findall(r"^\| ([A-Z, ]+) \| `(/[^`]*)` \| ([^|]*) \| ([^|]*) \|$", sect, re.M)
say(len(doc_rows) == 34, "doc table has %d rows (expected 34 rows = 35 operations; GET, PUT /settings is one row)" % len(doc_rows))
order = ["/health", "/version", "/openapi.yaml", "/ping", "/auth/login", "/auth/session", "/auth/logout", "/workspaces", "/workspaces/{ws}/items"]
def key_of(r): return (r[0].strip(), r[1])
for r in doc_rows:
    if key_of(r) not in rows: say(False, "no live test for doc row %s %s" % key_of(r))
# run in dependency-safe order
sequence = [("GET", "/health"), ("GET", "/version"), ("GET", "/openapi.yaml"), ("GET", "/ping"), ("POST", "/auth/login"), ("GET", "/auth/session"), ("POST", "/auth/logout"),
 ("GET", "/workspaces"), ("POST", "/workspaces"), ("DELETE", "/workspaces/{ws}"), ("GET", "/workspaces/{ws}/items"), ("GET", "/workspaces/{ws}/items/{key}"),
 ("PUT", "/workspaces/{ws}/items/{key}"), ("GET", "/workspaces/{ws}/items/{key}/versions"), ("POST", "/workspaces/{ws}/items/{key}/rollback"),
 ("DELETE", "/workspaces/{ws}/items/{key}"), ("POST", "/workspaces/{ws}/import"), ("GET", "/workspaces/{ws}/export"), ("POST", "/env"),
 ("GET", "/users"), ("POST", "/users"), ("POST", "/users/{id}/password"), ("GET", "/users/{id}/grants"), ("POST", "/users/{id}/grants"),
 ("DELETE", "/users/{id}/grants/{ws}"), ("DELETE", "/users/{id}"), ("GET", "/tokens"), ("POST", "/tokens"), ("DELETE", "/tokens/{id}"),
 ("GET, PUT", "/settings"), ("GET", "/server"), ("GET", "/audit"), ("POST", "/backup"), ("POST", "/restore")]
doc_keys = {key_of(r) for r in doc_rows}
for k in sequence:
    print("== %s %s   [doc: %s]" % (k[0], k[1], [r[3].strip() for r in doc_rows if key_of(r) == k]))
    try: rows[k]()
    except Exception as e: say(False, "exception in %s %s: %r" % (k[0], k[1], e))
# method-not-allowed + HEAD + Allow header, plus unknown paths
st, hd, j = call("POST", "/api/v1/health"); say(st == 405 and hd.get("Allow"), "POST /health -> %s Allow=%s (doc: 405 + Allow)" % (st, hd.get("Allow")))
st, hd, _ = call("HEAD", "/api/v1/health", raw=True); say(st == 200, "HEAD /health -> %s" % st)
st, hd, j = call("GET", "/api/v1/ping", "epk_invalid"); say(st == 401 and (j or {}).get("error", {}).get("code") == "unauthorized", "invalid token -> 401 unauthorized shape %s" % j)
st, hd, j = call("GET", "/api/v1/workspaces/dev/items/NOPE", A); say(j and j["error"]["code"] == "not_found", "error shape code=not_found")
big = json.dumps({"value": "x" * 70000}); st, _, _ = call("POST", "/api/v1/workspaces", A, big); expect("64 KiB JSON limit (doc 413) on POST /workspaces", st, {413})
st, _, _ = call("PUT", "/api/v1/workspaces/dev/items/BIG1", A, {"value": "y" * (1 << 20) + "z", "type": "secret", "sensitive": True}); expect("item value > 1 MiB (doc 400)", st, {400, 413})
# rate limit: 10 failures per minute -> 429 (run last; locks this IP for a minute)
import time; time.sleep(62)
codes = [call("GET", "/api/v1/ping", "epk_bad%d" % i)[0] for i in range(14)]
say(429 in codes and codes[:10] == [401] * 10, "rate limit after 10 failures: %s" % codes)
print("\nSUMMARY pass=%d fail=%d" % (npass, fails))
sys.exit(1 if fails else 0)
