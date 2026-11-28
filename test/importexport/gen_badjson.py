"""Writes malformed/odd JSON import files a.json..m.json into <outdir>. usage: gen_badjson.py <outdir>"""
import os
import sys

out = sys.argv[1]
cases = {
    "a": '{"A":1}',
    "b": '{"A":{"x":"y"}}',
    "c": '["x","y"]',
    "d": '{"A":"TOPSECRETv","B":',
    "e": '[{"key":"1bad","value":"TOPSECRETv"}]',
    "f": '[{"key":"OKK","value":"TOPSECRETv","type":"weird"}]',
    "g": "{}",
    "h": "[]",
    "i": '{"items":[],"workspace":"x"}',
    "j": '{"a-b":"TOPSECRET"}',
    "k": '{"A":null}',
    "l": '{"items":[{"key":"DOCK","value":"v"}],"workspace":"zzz","count":1}',
    "m": '[{"key":"MASKD","value":"ab****yz","masked":true}]',
    "n": '{"A":"v\\u0000nul"}',
}
for k, v in cases.items():
    with open(os.path.join(out, k + ".json"), "w") as f:
        f.write(v)
