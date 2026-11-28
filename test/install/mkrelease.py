#!/usr/bin/env python3
"""QA fake release generator for T21. Usage: mkrelease.py OUT_DIR BIN_DIR
BIN_DIR holds <os>_<arch>/ep[.exe]. Writes OUT_DIR/download/v<ver>/... for
a good release (1.0.0) and one tampered release per version 1.0.x (see SCENARIOS)."""
import hashlib, io, os, sys, tarfile, zipfile, shutil

out, bindir = sys.argv[1], sys.argv[2]
TARGETS = [("linux","amd64"),("linux","arm64"),("darwin","amd64"),("darwin","arm64"),("windows","amd64")]

def sha(b): return hashlib.sha256(b).hexdigest()
def aname(v, os_, arch): return f"envpin_{v}_{os_}_{arch}." + ("zip" if os_ == "windows" else "tar.gz")

def build(os_, arch, extra=None, omit_bin=False, symlink_bin=False):
    exe = "ep.exe" if os_ == "windows" else "ep"
    data = open(os.path.join(bindir, f"{os_}_{arch}", exe), "rb").read()
    files = [("LICENSE", b"license\n"), ("README.md", b"readme\n")]
    if not omit_bin: files.insert(0, (exe, data))
    files = (extra or []) + files
    buf = io.BytesIO()
    if os_ == "windows":
        with zipfile.ZipFile(buf, "w", zipfile.ZIP_DEFLATED) as z:
            for n, d in files: z.writestr(n, d)
    else:
        with tarfile.open(fileobj=buf, mode="w:gz") as t:
            for n, d in files:
                ti = tarfile.TarInfo(n); ti.size = len(d); ti.mode = 0o755
                t.addfile(ti, io.BytesIO(d))
    return buf.getvalue()

def write_release(v, mutate=None, checksums_mode="ok", build_kw=None):
    d = os.path.join(out, "download", "v" + v); os.makedirs(d, exist_ok=True)
    lines = []; blobs = {}
    for os_, arch in TARGETS:
        n = aname(v, os_, arch); blob = build(os_, arch, **(build_kw or {}))
        lines.append((sha(blob), n)); blobs[n] = blob
    served = dict(blobs)
    if mutate:
        for n in list(served): served[n] = mutate(n, served[n])
    for n, b in served.items(): open(os.path.join(d, n), "wb").write(b)
    cs = f"envpin_{v}_checksums.txt"
    if checksums_mode == "ok":
        txt = "".join(f"{h}  {n}\n" for h, n in lines)
    elif checksums_mode == "missing_line":
        txt = "".join(f"{h}  {n}\n" for h, n in lines if "_linux_amd64" not in n and "_windows_amd64" not in n)
    elif checksums_mode == "recompute":   # checksums match whatever is served
        txt = "".join(f"{sha(served[n])}  {n}\n" for h, n in lines)
    elif checksums_mode == "tampered_checksums":
        txt = "".join(f"{'0'*64}  {n}\n" for h, n in lines)
    elif checksums_mode == "star_upper":  # binary-mode '*' and uppercase digest
        txt = "".join(f"{h.upper()} *{n}\n" for h, n in lines)
    elif checksums_mode == "prefix_trap":  # similarly named entries first; real one later
        txt = "".join(f"{'1'*64}  evil-{n}\n{'2'*64}  {n}.bak\n" for h, n in lines) + "".join(f"{h}  {n}\n" for h, n in lines)
    elif checksums_mode == "none":
        return
    open(os.path.join(d, cs), "w", newline="\n").write(txt)

SCEN = {}
write_release("1.0.0")                                                     # good
write_release("1.0.1", mutate=lambda n, b: b[:-1] + bytes([b[-1] ^ 1]))    # archive modified, checksum original
write_release("1.0.2", checksums_mode="tampered_checksums")                # checksums file modified
write_release("1.0.3", checksums_mode="missing_line")                      # checksum line missing
write_release("1.0.4", checksums_mode="none")                              # checksums 404
write_release("1.0.5")                                                     # archive 404 (removed below)
for os_, arch in TARGETS: os.remove(os.path.join(out, "download", "v1.0.5", aname("1.0.5", os_, arch)))
html = b"<!DOCTYPE html><html><body>Not Found - GitHub</body></html>\n"
write_release("1.0.6", mutate=lambda n, b: html)                           # HTML instead of archive, checksum of the real one
write_release("1.0.7", mutate=lambda n, b: html, checksums_mode="recompute")  # HTML w/ MATCHING checksum
write_release("1.0.8", mutate=lambda n, b: b[: len(b)//2])                 # truncated, original checksum
write_release("1.0.9", mutate=lambda n, b: b[: len(b)//2], checksums_mode="recompute")  # truncated, matching checksum
write_release("1.0.10", build_kw=dict(extra=[("../evil-traversal", b"EVIL\n"), ("/tmp/evil-abs", b"EVIL\n"), ("../../evil-escape.txt", b"EVIL\n"), ("..\\..\\evil-escape2.txt", b"EVIL\n"), ("C:/evil-drive.txt", b"EVIL\n")]))  # evil paths, valid checksum
write_release("1.0.11", build_kw=dict(omit_bin=True))                      # no binary inside
write_release("1.0.12", checksums_mode="star_upper")                       # '*name' + uppercase digest (valid)
write_release("1.0.13", checksums_mode="prefix_trap")                      # near-miss names
write_release("1.0.14-rc.1")                                               # prerelease tag
os.makedirs(os.path.join(out, "api"), exist_ok=True)
open(os.path.join(out, "api", "latest.json"), "w").write('{"url":"x","tag_name": "v1.0.0","name":"v1.0.0"}\n')
print("release tree written to", out)

