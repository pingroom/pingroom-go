#!/usr/bin/env python3
"""Generate ../tables.go for package norm from Python's unicodedata.

Usage (from internal/norm):

    python3 -I gen/gen.py            # writes tables.go next to the package
    python3 -I gen/gen.py -          # prints the Go source to stdout
    python3 -I gen/gen.py PATH       # writes PATH

The tables are derived from `unicodedata.normalize`, so they match whatever
Unicode version this interpreter ships (printed in the header of tables.go).
Hangul syllables are not tabulated: norm.go decomposes and composes them
algorithmically.
"""

import os
import random
import sys
import unicodedata as ud

# Hangul constants (UAX #15, section 16). Only used to keep the algorithmic
# range out of the tables; the Go code has its own copy.
S_BASE, S_COUNT = 0xAC00, 11172
L_BASE, V_BASE, T_BASE = 0x1100, 0x1161, 0x11A7
V_COUNT, T_COUNT = 21, 28


def code_points():
    """Every scalar value: all code points except the surrogates."""
    for cp in range(0x110000):
        if not 0xD800 <= cp <= 0xDFFF:
            yield cp


def is_hangul_syllable(cp):
    return S_BASE <= cp < S_BASE + S_COUNT


def nfc(s):
    return ud.normalize("NFC", s)


def nfkc(s):
    return ud.normalize("NFKC", s)


def runes(s):
    return tuple(ord(c) for c in s)


def ccc_table():
    """Canonical combining classes as (lo, hi, class) ranges, class != 0."""
    out = []
    for cp in code_points():
        cc = ud.combining(chr(cp))
        if cc == 0:
            continue
        if out and out[-1][1] == cp - 1 and out[-1][2] == cc:
            out[-1][1] = cp
        else:
            out.append([cp, cp, cc])
    return out


class Blob:
    """A flat rune array with exact-duplicate sequences stored once."""

    def __init__(self):
        self.data = []
        self.index = {}

    def add(self, seq):
        if seq not in self.index:
            self.index[seq] = len(self.data)
            self.data.extend(seq)
        return self.index[seq]


def decomposition_tables(blob):
    """Full (recursive) decompositions, outside the Hangul syllable block.

    canon:  cp -> NFD(cp)   where it differs from cp
    compat: cp -> NFKD(cp)  where it differs from NFD(cp)

    A compatibility lookup tries `compat` first and then `canon`.
    """
    canon, compat = [], []
    for cp in code_points():
        if is_hangul_syllable(cp):
            continue
        ch = chr(cp)
        d = ud.normalize("NFD", ch)
        k = ud.normalize("NFKD", ch)
        if d != ch:
            canon.append((cp, blob.add(runes(d)), len(d)))
        if k != d:
            compat.append((cp, blob.add(runes(k)), len(k)))
    return canon, compat


def composition_table():
    """Primary composites as (first, second, composite), sorted.

    A canonical decomposition pair (a, b) of c is a primary composite iff
    NFC(a + b) == c. That drops singletons (one-rune decompositions, which are
    not pairs) and every composition exclusion (script-specific, post
    composition version, and non-starter decompositions).
    """
    out = []
    for cp in code_points():
        if is_hangul_syllable(cp):
            continue
        d = ud.decomposition(chr(cp))
        if not d or d.startswith("<"):
            continue
        parts = [int(x, 16) for x in d.split()]
        if len(parts) != 2:
            continue
        a, b = parts
        if nfc(chr(a) + chr(b)) == chr(cp):
            assert ud.combining(chr(cp)) == 0, hex(cp)
            out.append((a, b, cp))
    out.sort()
    assert len({(a, b) for a, b, _ in out}) == len(out)
    return out


def merge_ranges(cps):
    out = []
    for cp in sorted(cps):
        if out and out[-1][1] == cp - 1:
            out[-1][1] = cp
        else:
            out.append([cp, cp])
    return out


def unsafe_sets(compositions):
    """Runes that stop the "already normalized" fast path in norm.go.

    A string made only of other runes, with its combining classes in
    non-decreasing order between starters, is already normalized. A rune is
    unsafe when it changes under the form, or when it can combine with a
    preceding rune (second element of a primary composite, Hangul V or T).
    """
    combines_backward = {b for _, b, _ in compositions}
    combines_backward.update(range(V_BASE, V_BASE + V_COUNT))
    combines_backward.update(range(T_BASE + 1, T_BASE + T_COUNT))
    nfc_unsafe, nfkc_unsafe = set(), set()
    for cp in code_points():
        ch = chr(cp)
        back = cp in combines_backward
        if back or nfc(ch) != ch:
            nfc_unsafe.add(cp)
        if back or nfkc(ch) != ch:
            nfkc_unsafe.add(cp)
    return nfc_unsafe, nfkc_unsafe


def self_check_fast_path(nfc_unsafe, nfkc_unsafe):
    """Spot-check the claim behind unsafe_sets with random strings."""
    rng = random.Random(20261111)
    interesting = [
        cp
        for cp in code_points()
        if ud.combining(chr(cp)) or ud.decomposition(chr(cp)) or cp < 0x180
    ]
    interesting += rng.sample(range(0x110000), 4000)
    interesting = [cp for cp in interesting if not 0xD800 <= cp <= 0xDFFF]
    for unsafe, norm in ((nfc_unsafe, nfc), (nfkc_unsafe, nfkc)):
        safe = [cp for cp in interesting if cp not in unsafe]
        checked = 0
        for _ in range(250000):
            s = "".join(chr(rng.choice(safe)) for _ in range(rng.randint(1, 6)))
            last = 0
            ordered = True
            for c in s:
                cc = ud.combining(c)
                if cc and cc < last:
                    ordered = False
                last = cc
            if ordered:
                checked += 1
                assert norm(s) == s, s.encode("unicode_escape")
        assert checked > 50000, checked


# --- Go source emission ------------------------------------------------------


def hexrune(n):
    return "0x%04x" % n


def emit_list(entries, width=96):
    """Join pre-formatted entries ("a,", "b,") onto tab-indented lines."""
    lines, cur = [], "\t"
    for e in entries:
        piece = e if cur == "\t" else " " + e
        if len(cur) + len(piece) > width and cur != "\t":
            lines.append(cur)
            cur = "\t" + e
        else:
            cur += piece
    if cur != "\t":
        lines.append(cur)
    return "\n".join(lines)


def table(name, typ, entries, comment):
    body = emit_list(entries)
    return "// %s\nvar %s = []%s{\n%s\n}\n" % (comment, name, typ, body)


def main():
    out_path = (
        sys.argv[1]
        if len(sys.argv) > 1
        else os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "tables.go")
    )

    cccs = ccc_table()
    blob = Blob()
    canon, compat = decomposition_tables(blob)
    comps = composition_table()
    nfc_unsafe, nfkc_unsafe = unsafe_sets(comps)
    self_check_fast_path(nfc_unsafe, nfkc_unsafe)
    assert max(n for _, _, n in canon + compat) < 1 << 8  # decompEntry.n is a uint8
    assert len(blob.data) < 1 << 16  # decompEntry.off is a uint16

    parts = [
        "// Code generated by gen/gen.py; DO NOT EDIT.\n"
        "// Unicode version: %s (from Python %s unicodedata).\n" % (ud.unidata_version, sys.version.split()[0]),
        "package norm\n",
        '// unicodeVersion is the version of the Unicode Character Database the\n'
        '// tables below were generated from.\n'
        'const unicodeVersion = "%s"\n' % ud.unidata_version,
        "// minComposeSecond is the smallest second element of any primary composite.\n"
        "// Anything below it can never combine with a preceding rune.\n"
        "const minComposeSecond = %s\n" % hexrune(min(b for _, b, _ in comps)),
        table(
            "cccTable",
            "cccRange",
            ["{%s, %s, %d}," % (hexrune(lo), hexrune(hi), cc) for lo, hi, cc in cccs],
            "cccTable lists the runes with a non-zero canonical combining class,\n"
            "// sorted by rune.",
        ),
        table(
            "canonDecomps",
            "decompEntry",
            ["{%s, %d, %d}," % (hexrune(r), off, n) for r, off, n in canon],
            "canonDecomps maps a rune to its full canonical decomposition (NFD),\n"
            "// sorted by rune. The target runes live in decompRunes[off:off+n].\n"
            "// Hangul syllables are not listed.",
        ),
        table(
            "compatDecomps",
            "decompEntry",
            ["{%s, %d, %d}," % (hexrune(r), off, n) for r, off, n in compat],
            "compatDecomps maps a rune to its full compatibility decomposition (NFKD)\n"
            "// where that differs from its canonical one, sorted by rune.",
        ),
        table(
            "decompRunes",
            "rune",
            [hexrune(r) + "," for r in blob.data],
            "decompRunes holds the decomposition targets of canonDecomps and\n"
            "// compatDecomps.",
        ),
        table(
            "compositions",
            "composition",
            ["{%s, %s, %s}," % (hexrune(a), hexrune(b), hexrune(c)) for a, b, c in comps],
            "compositions lists the primary composites (first, second, result),\n"
            "// sorted by first then second. Composition exclusions are absent;\n"
            "// Hangul syllables are composed algorithmically.",
        ),
        table(
            "nfcUnsafe",
            "runeRange",
            ["{%s, %s}," % (hexrune(lo), hexrune(hi)) for lo, hi in merge_ranges(nfc_unsafe)],
            "nfcUnsafe lists the runes that rule out the NFC fast path: those NFC\n"
            "// changes plus those that can combine with a preceding rune.",
        ),
        table(
            "nfkcUnsafe",
            "runeRange",
            ["{%s, %s}," % (hexrune(lo), hexrune(hi)) for lo, hi in merge_ranges(nfkc_unsafe)],
            "nfkcUnsafe is nfcUnsafe for NFKC.",
        ),
    ]
    src = "\n".join(parts)

    if out_path == "-":
        sys.stdout.write(src)
    else:
        with open(out_path, "w", encoding="utf-8") as f:
            f.write(src)
    sys.stderr.write(
        "unicode %s: ccc ranges=%d canon=%d compat=%d decompRunes=%d compositions=%d "
        "nfcUnsafe ranges=%d nfkcUnsafe ranges=%d\n"
        % (
            ud.unidata_version,
            len(cccs),
            len(canon),
            len(compat),
            len(blob.data),
            len(comps),
            len(merge_ranges(nfc_unsafe)),
            len(merge_ranges(nfkc_unsafe)),
        )
    )


if __name__ == "__main__":
    main()
