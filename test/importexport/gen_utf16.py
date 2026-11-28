"""UTF-16 fixtures for import (BOM'd LE/BE, JSON, odd length, BOM-less, lone BOM, lone surrogate, CRLF).
usage: gen_utf16.py <outdir>"""
import os
import sys

out = sys.argv[1]
t = 'A_BE=1\nB_BE="h\u00e9llo \u65e5\u672c"\nexport C_BE=3\n'


def w(name, data):
    with open(os.path.join(out, name), "wb") as f:
        f.write(data)


w("be.env", b"\xfe\xff" + t.encode("utf-16-be"))
w("le.env", b"\xff\xfe" + t.encode("utf-16-le"))
w("le.json", b"\xff\xfe" + '{"J16":"v-\u00e9"}'.encode("utf-16-le"))
w("odd.env", b"\xff\xfe" + t.encode("utf-16-le") + b"x")
w("nobom16.env", t.encode("utf-16-le"))
w("lonebom.env", b"\xff\xfe")
w("lone_surr.env", b"\xff\xfe" + b"A\x00=\x00\x00\xd8\x00\x00\n\x00")
w("u16crlf.env", b"\xff\xfe" + "A_CR=1\r\nB_CR='x'\r\n".encode("utf-16-le"))
w("utf8bom_json.json", b"\xef\xbb\xbf" + b'{"J8":"v"}')
