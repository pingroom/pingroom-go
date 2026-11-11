#!/usr/bin/env python3
"""Generate ../testdata/golden.json: expected NFC/NFKC output from Python.

Usage (from internal/norm):

    python3 -I gen/golden.py            # writes testdata/golden.json
    python3 -I gen/golden.py PATH       # writes PATH

The file holds

  singles    every code point (surrogates excluded) whose NFC or NFKC differs
             from itself, and
  sequences  deterministic (fixed seed) multi-code-point strings that stress
             canonical reordering, composition, composition exclusions,
             Hangul, compatibility mappings and real-world scripts.

Each record is [in, nfc, nfkc]. A field is a space-separated list of
hexadecimal code points ("" is the empty string), with two abbreviations to
keep the file small: nfc "=" means "same as in", and nfkc "=" means "same as
nfc".
"""

import json
import os
import random
import sys
import unicodedata as ud

rng = random.Random(0x15_0_0)


def code_points():
    for cp in range(0x110000):
        if not 0xD800 <= cp <= 0xDFFF:
            yield cp


def hexs(s):
    return " ".join("%04X" % ord(c) for c in s)


def record(s):
    nfc = ud.normalize("NFC", s)
    nfkc = ud.normalize("NFKC", s)
    return [
        hexs(s),
        "=" if nfc == s else hexs(nfc),
        "=" if nfkc == nfc else hexs(nfkc),
    ]


# --- Pools -------------------------------------------------------------------

ALL = list(code_points())
ASSIGNED = [cp for cp in ALL if ud.category(chr(cp)) != "Cn"]
MARKS = [cp for cp in ALL if ud.combining(chr(cp))]
COMMON_MARKS = [cp for cp in MARKS if 0x300 <= cp <= 0x36F]
MARK_BY_CCC = {}
for _cp in MARKS:
    MARK_BY_CCC.setdefault(ud.combining(chr(_cp)), []).append(_cp)

CANON_PAIRS = []  # (a, b, composite) for every two-rune canonical decomposition
COMPAT = []  # code points with a compatibility mapping
for _cp in ALL:
    _d = ud.decomposition(chr(_cp))
    if not _d:
        continue
    if _d.startswith("<"):
        COMPAT.append(_cp)
    else:
        _p = [int(x, 16) for x in _d.split()]
        if len(_p) == 2:
            CANON_PAIRS.append((_p[0], _p[1], _cp))
SECOND = sorted({b for _, b, _ in CANON_PAIRS})
DECOMPOSABLE = sorted({c for _, _, c in CANON_PAIRS} | set(COMPAT))
INTERESTING = sorted(set(MARKS) | set(DECOMPOSABLE) | set(SECOND))


def block(lo, hi):
    """Assigned code points in lo..hi."""
    return [cp for cp in range(lo, hi + 1) if ud.category(chr(cp)) != "Cn"]


def pick(pool, lo=1, hi=6):
    return "".join(chr(rng.choice(pool)) for _ in range(rng.randint(lo, hi)))


ASCII_PRINTABLE = [cp for cp in range(0x20, 0x7F)]
ASCII_LETTERS = [ord(c) for c in "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"]
LATIN_BASES = [ord(c) for c in "aeiouyAEIOUYnNcCsSzZdDgGhHjJkKlLrRtTwW"]

out = {}  # insertion-ordered set of input strings


def add(*strings):
    for s in strings:
        out.setdefault(s, None)


# --- 0. Fixed cases ----------------------------------------------------------

add(
    "",
    "\0",
    "a",
    "hello world",
    "e\u0301",
    "\u00e9",
    "\u00e9\u0301",
    "e\u0301\u0301",
    "A\u030a",
    "\u212b",
    "\u00c5",
    "\u0958",
    "\u0915\u093c",
    "\u0915\u093c\u094d\u0937",
    "\u2126",
    "\u03a9",
    "\ufb1d",
    "\u05d9\u05b4",
    "\ufb01",
    "\u2126\u212a",
    "\uff30\uff2f\uff2e\uff27 \uff22\uff21\uff23\uff2b",
    "\uff50\uff41\uff59\uff50\uff41\uff4c\uff0e\uff43\uff4f\uff4d",
    "\ud55c",
    "\u1112\u1161\u11ab",
    "\u1112\u1161",
    "\uc7a0\u11a8",
    "\u1161",
    "\u11a8",
    "\u00a0",
    "\u3000",
    "\u2003",
    "H\u2082O",
    "x\u00b2",
    "\u24c5\u24de\u24c3\u24bc",
    "\U0001d400\U0001d401\U0001d402",
    "\U0001f468\u200d\U0001f469\u200d\U0001f467\u200d\U0001f466",
    "\U0001f3f3\ufe0f\u200d\U0001f308",
    "1\ufe0f\u20e3",
    "\u1e9b\u0323",
    "\u1e9b\u0323\u0323",
    "q\u0307\u0323",
    "q\u0323\u0307",
    "\u0344",
    "\u0f73",
    "\u0f75",
    "\u0f81",
    "\u2adc",
    "\U0001d15e",
    "\U0001d15e\U0001d165",
    "\ufffd",
    "\uffff",
    "\U0010ffff",
    "\ue000",
    "\U000f0000",
    "\u0378",  # unassigned
)

# --- 1. Canonical reordering --------------------------------------------------

# Bases with random runs of marks, mostly from the common block, in random order.
for _ in range(400):
    pool = COMMON_MARKS if rng.random() < 0.7 else MARKS
    add(chr(rng.choice(LATIN_BASES)) + pick(pool, 2, 6))

# One mark from each of several distinct combining classes, shuffled.
for _ in range(300):
    classes = rng.sample(sorted(MARK_BY_CCC), rng.randint(2, 6))
    marks = [rng.choice(MARK_BY_CCC[c]) for c in classes]
    rng.shuffle(marks)
    add(chr(rng.choice(LATIN_BASES)) + "".join(map(chr, marks)))

# Every ordered pair of distinct combining classes after a base.
reps = {c: ms[0] for c, ms in MARK_BY_CCC.items()}
for c1 in sorted(reps):
    for c2 in sorted(reps):
        if c1 != c2 and rng.random() < 0.15:
            add("a" + chr(reps[c1]) + chr(reps[c2]))

# Long mark stacks ("zalgo"), with starters interleaved.
for _ in range(40):
    s = chr(rng.choice(LATIN_BASES))
    for _ in range(rng.randint(12, 48)):
        s += chr(rng.choice(COMMON_MARKS if rng.random() < 0.9 else MARKS))
        if rng.random() < 0.05:
            s += chr(rng.choice(LATIN_BASES))
    add(s)

# Marks first, marks alone, marks after a non-starter.
for _ in range(60):
    add(pick(MARKS, 1, 4), pick(MARKS, 1, 4) + "a", "\u0301e" + pick(COMMON_MARKS, 1, 3))

# --- 2. Composition ------------------------------------------------------------

# Every canonical decomposition pair, composed and not, and the composite itself.
# This exercises the whole composition table and every composition exclusion.
for a, b, c in CANON_PAIRS:
    add(chr(a) + chr(b), chr(c))
    if rng.random() < 0.15:
        add(chr(a) + chr(b) + pick(COMMON_MARKS, 1, 2))
        add(chr(c) + pick(COMMON_MARKS, 1, 2))
    if rng.random() < 0.08:
        add("x" + chr(a) + chr(b) + "y", chr(a) + pick(COMMON_MARKS, 1, 2) + chr(b))

# Base followed by one or several marks that may or may not compose.
for _ in range(500):
    base = chr(rng.choice(LATIN_BASES + [b for b, _, _ in CANON_PAIRS][:200]))
    add(base + pick(SECOND, 1, 3))

# Blocking: a mark of equal or higher class in between prevents composition.
for _ in range(60):
    base = chr(rng.choice(LATIN_BASES))
    add(base + pick(COMMON_MARKS, 1, 1) + pick(SECOND, 1, 2))
    add(base + chr(rng.choice(MARK_BY_CCC[230])) + chr(rng.choice(MARK_BY_CCC[230])))
    add(base + chr(rng.choice(MARK_BY_CCC[220])) + chr(rng.choice(MARK_BY_CCC[230])))
    add(base + chr(rng.choice(MARK_BY_CCC[230])) + chr(rng.choice(MARK_BY_CCC[220])))

# Composition exclusions, singletons and non-starter decompositions, in context.
EXCLUDED = [
    0x0958, 0x0959, 0x095A, 0x095B, 0x095C, 0x095D, 0x095E, 0x095F, 0x09DC,
    0x09DD, 0x09DF, 0x0A33, 0x0A36, 0x0A59, 0x0A5A, 0x0A5B, 0x0A5E, 0x0B5C,
    0x0B5D, 0x0F43, 0x0F4D, 0x0F52, 0x0F57, 0x0F5C, 0x0F69, 0x0F76, 0x0F78,
    0x0F93, 0x0F9D, 0x0FA2, 0x0FA7, 0x0FAC, 0x0FB9, 0xFB1D, 0xFB1F, 0xFB2A,
    0xFB2B, 0xFB2C, 0xFB2D, 0xFB2E, 0xFB2F, 0xFB30, 0xFB31, 0xFB32, 0xFB33,
    0xFB34, 0xFB35, 0xFB36, 0xFB38, 0xFB39, 0xFB3A, 0xFB3B, 0xFB3C, 0xFB3E,
    0xFB40, 0xFB41, 0xFB43, 0xFB44, 0xFB46, 0xFB47, 0xFB48, 0xFB49, 0xFB4A,
    0xFB4B, 0xFB4C, 0xFB4D, 0xFB4E, 0x2126, 0x212A, 0x212B, 0x2000, 0x2001,
    0x037E, 0x0387, 0x1FEF, 0x1FBE, 0x2ADC, 0x1D15E, 0x1D15F, 0x1D160, 0x1D161,
    0x1D162, 0x1D163, 0x1D164, 0x1D1BB, 0x1D1BC, 0x1D1BD, 0x1D1BE, 0x1D1BF,
    0x1D1C0, 0x0340, 0x0341, 0x0343, 0x0344, 0x0F73, 0x0F75, 0x0F81,
]
for cp in EXCLUDED:
    ch = chr(cp)
    add(
        ch,
        "a" + ch + "b",
        ch + chr(rng.choice(COMMON_MARKS)),
        chr(rng.choice(LATIN_BASES)) + ch + chr(rng.choice(COMMON_MARKS)),
        ch + ch,
    )

# --- 3. Hangul ------------------------------------------------------------------

L = list(range(0x1100, 0x1113))
V = list(range(0x1161, 0x1176))
T = list(range(0x11A8, 0x11C3))
SYL = list(range(0xAC00, 0xD7A4))
LV = [0xAC00 + 588 * i + 28 * j for i in range(19) for j in range(21)]
LVT = [s for s in SYL if (s - 0xAC00) % 28 != 0]
ARCHAIC = (
    list(range(0x1113, 0x1160))
    + list(range(0x1176, 0x11A8))
    + list(range(0x11C3, 0x1200))
    + list(range(0xA960, 0xA97D))
    + list(range(0xD7B0, 0xD7C7))
    + list(range(0xD7CB, 0xD7FC))
    + [0x115F, 0x1160]
)
COMPAT_JAMO = list(range(0x3131, 0x318F)) + list(range(0xFFA0, 0xFFDD))
# Edge syllables and jamo around the algorithmic ranges.
add(
    "\uac00", "\ud7a3", "\uabff", "\ud7a4", "\u1100\u1161", "\u1112\u1175",
    "\u1112\u1175\u11c2", "\u1113\u1161", "\u1100\u1176", "\u1100\u11a7",
    "\uac00\u11a7", "\uac00\u11a8", "\uac00\u11c2", "\uac00\u11c3", "\uac01\u11a8",
    "\u11a7", "\u11c2", "\u1160", "\u115f\u1160", "\u1100\u1160",
)
for _ in range(500):
    kind = rng.randrange(14)
    r = rng.choice
    if kind == 0:
        s = chr(r(L)) + chr(r(V))
    elif kind == 1:
        s = chr(r(L)) + chr(r(V)) + chr(r(T))
    elif kind == 2:
        s = chr(r(LV)) + chr(r(T))
    elif kind == 3:
        s = chr(r(V))
    elif kind == 4:
        s = chr(r(T))
    elif kind == 5:
        s = chr(r(LVT)) + chr(r(T))
    elif kind == 6:
        s = chr(r(L)) + chr(r(L)) + chr(r(V)) + chr(r(V)) + chr(r(T)) + chr(r(T))
    elif kind == 7:
        s = chr(r(SYL)) + chr(r(V))
    elif kind == 8:
        s = "".join(chr(r(L + V + T + SYL + LV)) for _ in range(rng.randint(2, 6)))
    elif kind == 9:
        s = chr(r(L)) + chr(r(V)) + chr(r(COMMON_MARKS)) + chr(r(T))
    elif kind == 10:
        s = pick(ARCHAIC + L + V + T, 2, 6)
    elif kind == 11:
        s = pick(COMPAT_JAMO, 1, 6)
    elif kind == 12:
        s = chr(r(L)) + pick(COMPAT_JAMO, 1, 2) + chr(r(T))
    else:
        s = "".join(chr(r(SYL)) for _ in range(rng.randint(1, 5))) + "a\ud55c" + pick(T, 0, 1)
    add(s)

# --- 4. Fullwidth, halfwidth, ligatures, compatibility ------------------------

FULLWIDTH = [c + 0xFEE0 for c in range(0x21, 0x7F)]
HALFWIDTH_KANA = list(range(0xFF61, 0xFFA0))
add(
    "\uff30\uff2f\uff2e\uff27\u3000\uff22\uff21\uff23\uff2b",
    "\uff50\uff41\uff59\uff50\uff41\uff4c\uff0e\uff43\uff4f\uff4d",
    "\uff76\uff9e", "\uff8a\uff9f", "\uff66\uff9e", "\uff73\uff9e", "\uffe0\uffe1\uffe5\uffe6",
)
for _ in range(250):
    s = ""
    for _ in range(rng.randint(2, 12)):
        x = rng.random()
        if x < 0.55:
            s += chr(rng.choice(FULLWIDTH))
        elif x < 0.7:
            s += "\u3000"
        elif x < 0.85:
            s += chr(rng.choice(ASCII_PRINTABLE))
        else:
            s += chr(rng.choice(HALFWIDTH_KANA))
    add(s)
for _ in range(150):
    add(pick(HALFWIDTH_KANA + [0x3099, 0x309A, 0x309B, 0x309C] + block(0x3041, 0x30FF), 2, 6))

# Ligatures, squared and parenthesised CJK, letterlike symbols, fractions, etc.
for cp in (
    list(range(0xFB00, 0xFB07)) + list(range(0xFB13, 0xFB18)) + [0xFDFA, 0xFDFB, 0xFEFB, 0xFEFC]
    + [0x0132, 0x0133, 0x01C4, 0x01C5, 0x01C6, 0x01F1, 0x01F2, 0x01F3, 0x2025, 0x2026, 0x2033]
    + [0x2116, 0x2122, 0x2100, 0x2103, 0x2109, 0x2121, 0x212A, 0x3392, 0x33C2, 0x00BC, 0x00BD]
    + [0x2189, 0x2474, 0x2488, 0x3250, 0x32CC, 0x337F, 0x3300, 0x2460, 0x2160, 0x2169, 0x216F]
):
    add(chr(cp), "a" + chr(cp) + "b", chr(cp) + chr(cp))
for _ in range(500):
    s = pick(COMPAT, 1, 4)
    if rng.random() < 0.6:
        s = pick(ASCII_LETTERS, 0, 3) + s + pick(ASCII_PRINTABLE, 0, 3)
    add(s)

# Superscripts, subscripts, modifier letters, circled and enclosed characters,
# mathematical alphanumerics.
SUPSUB = (
    [0xB2, 0xB3, 0xB9, 0x2070, 0x2071] + list(range(0x2074, 0x208F)) + list(range(0x2090, 0x209D))
    + list(range(0x2B0, 0x2B9)) + list(range(0x1D2C, 0x1D6B))
)
CIRCLED = list(range(0x2460, 0x24EB)) + list(range(0x3251, 0x32C0)) + list(range(0x1F110, 0x1F190))
MATH = block(0x1D400, 0x1D7FF) + block(0x2100, 0x214F)
for _ in range(60):
    add(pick(ASCII_LETTERS, 1, 2) + pick(SUPSUB, 1, 4))
    add(pick(CIRCLED, 1, 6))
    add(pick(MATH, 1, 8), pick(ASCII_LETTERS, 1, 3) + pick(MATH, 1, 3) + pick(ASCII_LETTERS, 0, 2))
add("H\u2082O", "x\u00b2+y\u00b2", "E=mc\u00b2", "10\u207b\u2076", "\u207f", "\u2460\u2461\u2462", "\u24c5\u24de\u24c3\u24bc")

# Spaces and format characters.
SPACES = (
    [0x20, 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0x85, 0x200B, 0x200C, 0x200D, 0xFEFF, 0x2060]
    + list(range(0x2000, 0x200B))
)
for _ in range(60):
    add(pick(SPACES, 1, 5), "a" + pick(SPACES, 1, 3) + "b", pick(ASCII_LETTERS, 1, 3) + pick(SPACES, 1, 2) + pick(FULLWIDTH, 1, 3))
for cp in SPACES:
    add(chr(cp), "x" + chr(cp) + "y")

# --- 5. Emoji and ZWJ sequences ------------------------------------------------

EMOJI = block(0x1F300, 0x1FAFF) + block(0x2600, 0x27BF) + block(0x1F600, 0x1F64F)
EMOJI_ODD = [0xA9, 0xAE, 0x203C, 0x2049, 0x2122, 0x2139, 0x24C2, 0x3297, 0x3299, 0x1F201, 0x1F202, 0x1F21A, 0x1F250]
MODIFIERS = [0xFE0F, 0xFE0E, 0x200D, 0x20E3, 0x1F3FB, 0x1F3FC, 0x1F3FD, 0x1F3FE, 0x1F3FF] + list(range(0xE0020, 0xE0080))
add(
    "\U0001f468\u200d\U0001f469\u200d\U0001f467", "\U0001f3f3\ufe0f\u200d\U0001f308",
    "\U0001f44d\U0001f3fd", "1\ufe0f\u20e3", "#\ufe0f\u20e3", "\u2764\ufe0f", "\U0001f1e6\U0001f1ea",
    "\U0001f1fa\U0001f1f8\U0001f1ec\U0001f1e7", "\u00a9\ufe0f", "\u2122\ufe0f", "\u203c\ufe0f", "\u2049\ufe0f",
    "\u2139\ufe0f", "\u24c2\ufe0f", "\u3297\ufe0f", "\U0001f201", "\U0001f3f4\U000e0067\U000e0062\U000e0065\U000e006e\U000e0067\U000e007f",
)
for _ in range(300):
    s = ""
    for _ in range(rng.randint(1, 7)):
        x = rng.random()
        if x < 0.5:
            s += chr(rng.choice(EMOJI))
        elif x < 0.7:
            s += chr(rng.choice(MODIFIERS))
        elif x < 0.85:
            s += chr(rng.choice(EMOJI_ODD))
        else:
            s += chr(rng.choice(ASCII_PRINTABLE))
    add(s)
for _ in range(60):
    add("".join(chr(rng.randint(0x1F1E6, 0x1F1FF)) for _ in range(rng.randint(2, 6))))

# --- 6. Scripts ----------------------------------------------------------------

ARABIC_LETTERS = block(0x0621, 0x064A) + block(0x066E, 0x06D3) + [0x06FA, 0x06FB, 0x06FC, 0x06FF]
HARAKAT = list(range(0x64B, 0x653)) + [0x670] + list(range(0x6D6, 0x6EE)) + [0x653, 0x654, 0x655, 0x656]
ARABIC_PRES = block(0xFB50, 0xFDFF) + block(0xFE70, 0xFEFC)
ARABIC_DIGITS = list(range(0x660, 0x66A)) + list(range(0x6F0, 0x6FA))
PERSIAN = ["\u0633\u0644\u0627\u0645", "\u067e\u06cc\u0646\u06af \u0631\u0648\u0645", "\u0645\u06cc\u200c\u062e\u0648\u0627\u0647\u0645",
           "\u06a9\u06cc\u0641", "\u0698\u0627\u0644\u0647", "\u0686\u0627\u06cc", "\u06af\u0644"]
add(*PERSIAN)
add("\u0627\u0653", "\u0627\u0654", "\u0627\u0655", "\u0648\u0654", "\u064a\u0654", "\u0647\u0654", "\u06d5\u0654",
    "\u06c1\u0654", "\u06d2\u0654", "\u0651\u064e", "\u064e\u0651", "\u0651\u064b\u0650", "\u0644\u0627", "\ufefb")
for _ in range(400):
    s = ""
    for _ in range(rng.randint(1, 6)):
        s += chr(rng.choice(ARABIC_LETTERS))
        s += pick(HARAKAT, 0, 3) if rng.random() < 0.5 else ""
        if rng.random() < 0.1:
            s += chr(rng.choice([0x200C, 0x200D, 0x20, 0x60C, 0x61B]))
        if rng.random() < 0.1:
            s += chr(rng.choice(ARABIC_DIGITS))
    add(s)
for _ in range(120):
    add(pick(ARABIC_PRES, 1, 6), pick(ARABIC_PRES, 1, 3) + pick(HARAKAT, 1, 2))
    add(pick(ARABIC_LETTERS, 1, 3) + pick(ARABIC_DIGITS, 1, 3) + " " + pick(ASCII_LETTERS, 1, 3))

CYRILLIC = block(0x0400, 0x04FF)
add("\u0438\u0306", "\u0418\u0306", "\u0435\u0308", "\u0415\u0308", "\u0456\u0308", "\u0413\u0301", "\u0423\u0306",
    "\u0419", "\u0401", "\u0407", "\u04d0", "\u0410\u0306\u0301")
for _ in range(200):
    s = pick(CYRILLIC, 1, 5)
    if rng.random() < 0.5:
        s += pick([0x300, 0x301, 0x306, 0x308, 0x30A, 0x30B, 0x30C, 0x483, 0x484, 0x485, 0x486, 0x487], 1, 3)
    if rng.random() < 0.3:
        s = pick(ASCII_LETTERS, 1, 3) + s
    add(s)
for cp in (0x0438, 0x0435, 0x0456, 0x0443, 0x0430, 0x0433, 0x043e):
    add(chr(cp) + pick([0x306, 0x308, 0x301, 0x30F, 0x311], 1, 2))

# Indic scripts and other Brahmic scripts: nukta, virama, split vowels.
INDIC_BLOCKS = [
    (0x0900, 0x097F), (0x0980, 0x09FF), (0x0A00, 0x0A7F), (0x0A80, 0x0AFF), (0x0B00, 0x0B7F),
    (0x0B80, 0x0BFF), (0x0C00, 0x0C7F), (0x0C80, 0x0CFF), (0x0D00, 0x0D7F), (0x0D80, 0x0DFF),
    (0x0E00, 0x0E7F), (0x0E80, 0x0EFF), (0x0F00, 0x0FFF), (0x1000, 0x109F), (0x1780, 0x17FF),
    (0x1B00, 0x1B7F), (0xA980, 0xA9DF), (0x11000, 0x1107F), (0x11100, 0x1114F), (0x11180, 0x111DF),
]
DEVANAGARI = block(0x0900, 0x097F)
DEV_CONSONANTS = list(range(0x0915, 0x093A)) + list(range(0x0958, 0x0960))
add("\u0915\u093c", "\u0916\u093c", "\u0917\u093c", "\u091c\u093c", "\u0921\u093c", "\u0922\u093c", "\u092b\u093c",
    "\u092f\u093c", "\u0928\u093c", "\u0930\u093c", "\u0933\u093c", "\u0929", "\u0931", "\u0934", "\u0958", "\u0959",
    "\u095a", "\u095b", "\u095c", "\u095d", "\u095e", "\u095f", "\u0915\u094d\u0937", "\u0915\u093c\u094d",
    "\u0915\u094d\u093c", "\u0915\u0951\u093c", "\u0915\u093c\u0951", "\u0928\u093c\u094d\u0928\u093c",
    "\u0e33", "\u0eb3", "\u0b94\u0bd7", "\u0b92\u0bd7", "\u0bc6\u0bbe", "\u0bc7\u0bbe", "\u0bc6\u0bd7",
    "\u09c7\u09be", "\u09c7\u09d7", "\u0b47\u0b3e", "\u0b47\u0b56", "\u0c46\u0c56", "\u0cbf\u0cd5", "\u0cc6\u0cc2\u0cd5",
    "\u0d46\u0d3e", "\u0d47\u0d3e", "\u0dd9\u0dca", "\u0dd9\u0dcf\u0dca", "\u0f40\u0fb5", "\u0f71\u0f72", "\u0f71\u0f80",
    "\u0f43", "\u0f42\u0fb7", "\u1025\u102e", "\u1b05\u1b35", "\u1b06\u1b35")
for _ in range(300):
    lo, hi = rng.choice(INDIC_BLOCKS)
    add(pick(block(lo, hi), 1, 6))
for _ in range(200):
    s = ""
    for _ in range(rng.randint(1, 4)):
        s += chr(rng.choice(DEV_CONSONANTS))
        x = rng.random()
        if x < 0.4:
            s += "\u093c"
        if x > 0.6:
            s += "\u094d"
        if rng.random() < 0.5:
            s += chr(rng.choice([0x93E, 0x93F, 0x940, 0x941, 0x947, 0x948, 0x94B, 0x94C]))
        if rng.random() < 0.15:
            s += chr(rng.choice([0x951, 0x952, 0x953, 0x954, 0x901, 0x902, 0x903]))
    add(s)
for _ in range(120):
    lo, hi = rng.choice(INDIC_BLOCKS)
    add(pick(block(lo, hi), 1, 3) + pick([m for m in MARKS if lo <= m <= hi] or [0x93C], 1, 3))

# Greek.
GREEK = block(0x0370, 0x03FF) + block(0x1F00, 0x1FFF)
add("\u03b1\u0345\u0301", "\u03b1\u0301\u0345", "\u03b1\u0313\u0301\u0345", "\u03b1\u0345", "\u1f71", "\u03ac", "\u0387",
    "\u00b7", "\u037e", ";", "\u1fef", "`", "\u0390", "\u03b9\u0308\u0301", "\u03b9\u0301\u0308", "\u03c5\u0308\u0301",
    "\u1fbe", "\u03b9", "\u0340", "\u0341", "\u0343", "\u03d3", "\u03d2\u0301", "\u03d2\u0308", "\u1f80", "\u1f88")
for _ in range(200):
    s = pick(GREEK, 1, 5)
    if rng.random() < 0.5:
        s += pick([0x300, 0x301, 0x303, 0x304, 0x306, 0x308, 0x313, 0x314, 0x342, 0x343, 0x345], 1, 3)
    add(s)

# Hebrew.
HEBREW = list(range(0x05D0, 0x05EB)) + list(range(0xFB1D, 0xFB50))
POINTS = list(range(0x0591, 0x05BE)) + [0x05BF, 0x05C1, 0x05C2, 0x05C4, 0x05C5, 0x05C7]
add("\u05d9\u05b4", "\ufb1d", "\u05e9\u05c1\u05bc", "\u05e9\u05bc\u05c1", "\u05e9\u05c1", "\ufb2a", "\ufb2c", "\ufb4b")
for _ in range(150):
    s = ""
    for _ in range(rng.randint(1, 4)):
        s += chr(rng.choice(HEBREW)) + pick(POINTS, 0, 3)
    add(s)

# Latin, with stacked marks (Vietnamese and friends) and compatibility oddities.
LATIN = block(0x00C0, 0x024F) + block(0x1E00, 0x1EFF) + block(0xA720, 0xA7FF) + block(0xFF21, 0xFF5A)
add("\u1ec7", "e\u0323\u0302", "e\u0302\u0323", "\u1ea1\u0302", "a\u0323\u0302", "\u00e2\u0323", "\u0149", "\u017f",
    "\u01c4", "\u01c5", "\u01c6", "\u01f0", "j\u030c", "\u0132", "\u013f", "L\u00b7", "\u1e9b\u0323", "\u1e9b",
    "\u1e0b\u0323", "d\u0307\u0323", "d\u0323\u0307", "\u1e0d\u0307", "\u01d5", "\u01d6", "\u00dc\u0304",
    "U\u0308\u0304", "\u1e68", "S\u0323\u0307", "\u1e69", "\u0227\u0304", "\u01e0", "\u1eb0", "\u0102\u0300")
for _ in range(300):
    s = pick(LATIN, 1, 4)
    if rng.random() < 0.6:
        s += pick(COMMON_MARKS, 1, 3)
    if rng.random() < 0.4:
        s = pick(ASCII_LETTERS, 1, 4) + s
    add(s)

# CJK, kana and compatibility ideographs.
CJK = (
    block(0xF900, 0xFAFF) + block(0x2F800, 0x2FA1D) + block(0x2F00, 0x2FD5) + block(0x2E80, 0x2EF3)
    + block(0x3000, 0x303F) + block(0x3040, 0x30FF) + block(0x3400, 0x3420) + block(0x4E00, 0x4E20)
    + [0xFE00, 0xFE01, 0xE0100]
)
add("\u304b\u3099", "\u30ab\u3099", "\u30fd\u3099", "\u3046\u3099", "\u309d\u3099", "\u304b\u309b", "\u30ab\u309c",
    "\u304b\u3099\u3099", "\u3099\u304b", "\u30ab\u3099\u3099", "\uf900", "\U0002f800", "\u8c48", "\u2f00", "\u3036")
for _ in range(250):
    add(pick(CJK, 1, 6))

# --- 7. ASCII mixes and random strings -----------------------------------------

for _ in range(400):
    s = ""
    for _ in range(rng.randint(2, 12)):
        if rng.random() < 0.65:
            s += chr(rng.choice(ASCII_PRINTABLE))
        else:
            s += chr(rng.choice(INTERESTING))
    add(s)

# Realistic names and labels.
add(
    "Caf\u00e9", "Cafe\u0301", "Cr\u00e8me br\u00fbl\u00e9e", "Cre\u0300me bru\u0302le\u0301e", "na\u00efve", "nai\u0308ve",
    "Z\u00fcrich", "Zu\u0308rich", "S\u00e3o Paulo", "Sa\u0303o Paulo", "Se\u00f1or", "Sen\u0303or", "\u00c5ngstr\u00f6m",
    "A\u030angstro\u0308m", "Ond\u0159ej", "Ondr\u030cej", "\u0141\u00f3d\u017a", "Bj\u00f6rk", "Fran\u00e7ois", "Franc\u0327ois",
    "pingroom.io", "PingRoom", "ping-room_01", "Room \u2461", "caf\u00e9 \u2615", "\u0645\u0631\u062d\u0628\u0627", "\u4f60\u597d",
    "\u3053\u3093\u306b\u3061\u306f", "\ud55c\uae00", "\u1112\u1161\u11ab\u1100\u1173\u11af", "\u0928\u092e\u0938\u094d\u0924\u0947",
    "\u0e2a\u0e27\u0e31\u0e2a\u0e14\u0e35", "\u03b1\u03b2\u03b3", "\u0410\u0411\u0412", "\ufb01nd", "o\ufb03ce", "\u2160\u2161\u2162",
    "\uff21\uff22\uff23123", "\uff10\uff11\uff12", "a\u00a0b", "a\u3000b", "a\u2003b", "a\u200bb", "a\ufeffb",
)

# Random sequences over every code point (unassigned, private use and
# noncharacters included): most are unchanged and must stay unchanged.
for _ in range(250):
    add("".join(chr(rng.choice(ALL)) for _ in range(rng.randint(1, 5))))
for _ in range(100):
    add(pick(ASSIGNED, 1, 5) + pick(MARKS, 0, 2))

assert len(out) >= 3000, len(out)


def main():
    path = (
        sys.argv[1]
        if len(sys.argv) > 1
        else os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "testdata", "golden.json")
    )
    singles = []
    for cp in ALL:
        r = record(chr(cp))
        if r[1] != "=" or r[2] != "=":
            singles.append(r)
    sequences = [record(s) for s in out]

    def lines(records):
        return ",\n".join(json.dumps(r, separators=(",", ":")) for r in records)

    with open(path, "w", encoding="utf-8") as f:
        f.write('{"unicode":%s,\n' % json.dumps(ud.unidata_version))
        f.write('"format":%s,\n' % json.dumps(
            "records are [in, nfc, nfkc]; fields are space-separated hex code points; "
            "nfc '=' means same as in, nfkc '=' means same as nfc"))
        f.write('"singles":[\n%s\n],\n' % lines(singles))
        f.write('"sequences":[\n%s\n]}\n' % lines(sequences))
    sys.stderr.write("unicode %s: singles=%d sequences=%d\n" % (ud.unidata_version, len(singles), len(sequences)))


if __name__ == "__main__":
    main()
