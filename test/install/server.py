#!/usr/bin/env python3
"""QA static server for T21. Usage: server.py ROOT PORT
Serves ROOT. Special: /download/v1.0.15/* is a copy of v1.0.0 whose archive transfers are
cut mid-stream (Content-Length says full, connection closes at half)."""
import http.server, os, sys, re
root, port = sys.argv[1], int(sys.argv[2])
os.chdir(root)

class H(http.server.SimpleHTTPRequestHandler):
    def do_GET(self):
        m = re.match(r"^/download/v1\.0\.15/(envpin_1\.0\.15_(.*))$", self.path)
        if m:
            src = os.path.join(root, "download", "v1.0.0", "envpin_1.0.0_" + m.group(2))
            if not os.path.exists(src):
                self.send_error(404); return
            data = open(src, "rb").read()
            if m.group(2) != "checksums.txt":
                self.send_response(200)
                self.send_header("Content-Length", str(len(data)))
                self.end_headers()
                self.wfile.write(data[: len(data) // 2]); self.wfile.flush()
                self.close_connection = True
                self.connection.close()
                return
            data = data.replace(b"envpin_1.0.0_", b"envpin_1.0.15_")
            self.send_response(200); self.send_header("Content-Length", str(len(data))); self.end_headers()
            self.wfile.write(data); return
        super().do_GET()
    def log_message(self, fmt, *a):
        sys.stderr.write("REQ " + (fmt % a) + "\n"); sys.stderr.flush()

http.server.ThreadingHTTPServer(("127.0.0.1", port), H).serve_forever()
