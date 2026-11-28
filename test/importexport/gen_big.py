"""Big .env files: gen_big.py <outdir>. k4000.env (4000 keys), big15.env (~15 MiB, 900-byte values),
big17.env (>16 MiB, must be refused with 413)."""
import os
import sys

out = sys.argv[1]
with open(os.path.join(out, "k4000.env"), "wb") as f:
    for n in range(4000):
        f.write(b"K4000_%d=value%d\n" % (n, n))


def big(name, mib):
    with open(os.path.join(out, name), "wb") as f:
        n = 0
        while f.tell() < mib * 1024 * 1024:
            f.write(b"KEY_%d=%s\n" % (n, b"x" * 900))
            n += 1
        return n


print(big("big15.env", 15), big("big17.env", 17))
