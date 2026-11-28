#!/usr/bin/env python3
"""QA TLS+redirect server for T21. Usage: tlsserver.py ROOT TLSPORT HTTPPORT CERT KEY
- HTTPS on TLSPORT, plain HTTP on HTTPPORT, both serve ROOT.
- https://.../rh/<path>  -> 302 to http://127.0.0.1:HTTPPORT/<path>   (https->http downgrade)
- https://.../rs/<path>  -> 302 to https://127.0.0.1:TLSPORT/<path>   (https->https, control)"""
import http.server, os, ssl, sys, threading
root, tlsport, httpport, cert, key = sys.argv[1], int(sys.argv[2]), int(sys.argv[3]), sys.argv[4], sys.argv[5]
os.chdir(root)

class Plain(http.server.SimpleHTTPRequestHandler):
    def log_message(self, f, *a): sys.stderr.write("HTTP-REQ " + (f % a) + "\n"); sys.stderr.flush()

class Tls(Plain):
    def do_GET(self):
        for pre, tgt in (("/rh/", "http://127.0.0.1:%d/" % httpport), ("/rs/", "https://127.0.0.1:%d/" % tlsport)):
            if self.path.startswith(pre):
                self.send_response(302); self.send_header("Location", tgt + self.path[len(pre):]); self.send_header("Content-Length", "0"); self.end_headers(); return
        super().do_GET()
    def log_message(self, f, *a): sys.stderr.write("TLS-REQ " + (f % a) + "\n"); sys.stderr.flush()

h = http.server.ThreadingHTTPServer(("127.0.0.1", httpport), Plain)
threading.Thread(target=h.serve_forever, daemon=True).start()
t = http.server.ThreadingHTTPServer(("127.0.0.1", tlsport), Tls)
ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); ctx.load_cert_chain(cert, key)
t.socket = ctx.wrap_socket(t.socket, server_side=True)
t.serve_forever()
