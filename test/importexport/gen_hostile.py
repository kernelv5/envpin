"""Generate a flat JSON import file of hostile values (all 1- and 2-atom combos plus a seeded
sample of 3-atom combos) to hammer .env quoting. usage: gen_hostile.py <out.json> [n3]"""
import itertools
import json
import random
import sys

atoms = [
    "'", '"', "\\", "$", "`", "\n", "\r", "\r\n", " ", "#", "$(touch pwn_d)", "`touch pwn_b`", "${X}", "$X",
    "a", "!", "~", "*", "?", ";", "&", "|", "<", ">", "(", ")", "{a,b}", "\t", "\u00e9", "\U0001f510", "%", "=", "-",
    "\\n", "\\$", "\\`", '\\"', "\\\\", "[a-z]", "^", "@", ",", ":", "/", "\\\n", "\u2028", "\x01", "\x1b[31m",
]
vals = []
vals.extend(atoms)
for a, b in itertools.product(atoms, repeat=2):
    vals.append(a + b)
rnd = random.Random(1337)
n3 = int(sys.argv[2]) if len(sys.argv) > 2 else 3000
for _ in range(n3):
    vals.append("".join(rnd.choice(atoms) for _ in range(3)))
# extra shapes
vals += [
    "line1\nline2\n", "\nleading newline", "trailing space ", " leading space", "it's a \"mix\" of $things `here`",
    "-----BEGIN KEY-----\nabc\ndef\n-----END KEY-----\n", "C:\\Users\\x\\", "end with backslash\\", "'single'", '"double"',
    "a" * 5000 + "'" + "b" * 5000, "$(touch pwn_d2)'", "`touch pwn_b2`\n", "x" * 100,
]
seen = {}
for v in vals:
    if v == "" or v in seen.values():
        continue
    seen["H%05d" % len(seen)] = v
json.dump(seen, open(sys.argv[1], "w", encoding="utf-8"), ensure_ascii=True)
print(len(seen), "values")
