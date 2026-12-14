#!/usr/bin/env python3

import subprocess
import sys


def codepoints():
    cps = set()

    def add_charset(enc):
        for lead in range(0xA1, 0xFF):
            for trail in range(0xA1, 0xFF):
                try:
                    ch = bytes([lead, trail]).decode(enc)
                except Exception:
                    continue
                for c in ch:
                    cps.add(ord(c))

    add_charset("gb2312")
    add_charset("euc_jp")
    add_charset("euc_kr")

    for a, b in [
        (0x3000, 0x303F),
        (0x3040, 0x309F),
        (0x30A0, 0x30FF),
        (0x31F0, 0x31FF),
        (0xFF00, 0xFFEF),
    ]:
        cps.update(range(a, b + 1))

    return sorted(c for c in cps if c >= 0x2000)


def main():
    if len(sys.argv) != 3:
        sys.exit("usage: gen_cjk_subset.py <full-cjk.otf> <output.otf>")
    src, out = sys.argv[1], sys.argv[2]
    unicodes = ",".join("%04X" % c for c in codepoints())
    subprocess.run(
        [
            "pyftsubset",
            src,
            "--unicodes=" + unicodes,
            "--output-file=" + out,
            "--layout-features=*",
            "--drop-tables+=DSIG",
            "--name-IDs=1,2,3,4,6",
        ],
        check=True,
    )


if __name__ == "__main__":
    main()
