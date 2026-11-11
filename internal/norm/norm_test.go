package norm

import (
	_ "embed" // for go:embed
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// golden.json is generated from Python's unicodedata by gen/golden.py.
//
//go:embed testdata/golden.json
var goldenJSON []byte

type goldenCase struct{ in, nfc, nfkc string }

type golden struct {
	unicode   string
	singles   []goldenCase // every code point that NFC or NFKC changes
	sequences []goldenCase // stress sequences
}

var (
	goldenOnce sync.Once
	goldenData golden
)

// loadGolden decodes testdata/golden.json once. See gen/golden.py for the
// format: hex code point lists, with "=" abbreviating "same as the input"
// (nfc) and "same as nfc" (nfkc).
func loadGolden(t testing.TB) *golden {
	t.Helper()
	goldenOnce.Do(func() {
		var raw struct {
			Unicode   string      `json:"unicode"`
			Singles   [][3]string `json:"singles"`
			Sequences [][3]string `json:"sequences"`
		}
		if err := json.Unmarshal(goldenJSON, &raw); err != nil {
			t.Fatalf("decoding golden.json: %v", err)
		}
		decode := func(recs [][3]string) []goldenCase {
			cases := make([]goldenCase, len(recs))
			for i, r := range recs {
				c := goldenCase{in: hexRunes(t, r[0])}
				c.nfc = c.in
				if r[1] != "=" {
					c.nfc = hexRunes(t, r[1])
				}
				c.nfkc = c.nfc
				if r[2] != "=" {
					c.nfkc = hexRunes(t, r[2])
				}
				cases[i] = c
			}
			return cases
		}
		goldenData = golden{raw.Unicode, decode(raw.Singles), decode(raw.Sequences)}
	})
	return &goldenData
}

// hexRunes turns "0065 0301" into "e\u0301".
func hexRunes(t testing.TB, s string) string {
	t.Helper()
	var sb strings.Builder
	for _, f := range strings.Fields(s) {
		v, err := strconv.ParseUint(f, 16, 32)
		if err != nil {
			t.Fatalf("bad hex %q in golden.json: %v", f, err)
		}
		sb.WriteRune(rune(v))
	}
	return sb.String()
}

// show renders s as code points for failure messages.
func show(s string) string {
	var parts []string
	for _, r := range s {
		parts = append(parts, strconv.FormatInt(int64(r), 16))
	}
	return "[" + strings.Join(parts, " ") + "]"
}

// reporter stops a loop of checks from drowning the log.
type reporter struct {
	t      *testing.T
	failed int
}

func (r *reporter) errorf(format string, args ...any) {
	r.t.Helper()
	r.failed++
	if r.failed <= 20 {
		r.t.Errorf(format, args...)
	}
}

func checkCase(r *reporter, c goldenCase) {
	r.t.Helper()
	if got := NFC(c.in); got != c.nfc {
		r.errorf("NFC(%s) = %s, want %s", show(c.in), show(got), show(c.nfc))
	}
	if got := NFKC(c.in); got != c.nfkc {
		r.errorf("NFKC(%s) = %s, want %s", show(c.in), show(got), show(c.nfkc))
	}
}

func TestGoldenUnicodeVersion(t *testing.T) {
	if g := loadGolden(t); g.unicode != unicodeVersion {
		t.Fatalf("golden.json is for Unicode %s, tables.go for %s; regenerate both", g.unicode, unicodeVersion)
	}
}

func TestGoldenSingleCodePoints(t *testing.T) {
	g := loadGolden(t)
	if len(g.singles) < 4000 {
		t.Fatalf("only %d single code point records, golden.json looks truncated", len(g.singles))
	}
	r := &reporter{t: t}
	for _, c := range g.singles {
		checkCase(r, c)
	}
}

func TestGoldenSequences(t *testing.T) {
	g := loadGolden(t)
	if len(g.sequences) < 3000 {
		t.Fatalf("only %d sequences, golden.json looks truncated", len(g.sequences))
	}
	r := &reporter{t: t}
	for _, c := range g.sequences {
		checkCase(r, c)
	}
}

// Every scalar value that golden.json does not list as changing must be left
// alone by both forms.
func TestUnlistedCodePointsUnchanged(t *testing.T) {
	g := loadGolden(t)
	listed := make([]bool, 0x110000)
	for _, c := range g.singles {
		listed[[]rune(c.in)[0]] = true
	}
	r := &reporter{t: t}
	for cp := rune(0); cp <= 0x10FFFF; cp++ {
		if 0xD800 <= cp && cp <= 0xDFFF || listed[cp] {
			continue
		}
		s := string(cp)
		if got := NFC(s); got != s {
			r.errorf("NFC(%s) = %s, want it unchanged", show(s), show(got))
		}
		if got := NFKC(s); got != s {
			r.errorf("NFKC(%s) = %s, want it unchanged", show(s), show(got))
		}
	}
}

func TestIdempotent(t *testing.T) {
	g := loadGolden(t)
	r := &reporter{t: t}
	for _, cases := range [][]goldenCase{g.singles, g.sequences} {
		for _, c := range cases {
			nfc, nfkc := NFC(c.in), NFKC(c.in)
			if got := NFC(nfc); got != nfc {
				r.errorf("NFC not idempotent on %s: %s then %s", show(c.in), show(nfc), show(got))
			}
			if got := NFKC(nfkc); got != nfkc {
				r.errorf("NFKC not idempotent on %s: %s then %s", show(c.in), show(nfkc), show(got))
			}
			if got := NFKC(nfc); got != nfkc {
				r.errorf("NFKC(NFC(x)) != NFKC(x) for %s: %s vs %s", show(c.in), show(got), show(nfkc))
			}
		}
	}
}

func TestExplicit(t *testing.T) {
	tests := []struct {
		name, in, nfc, nfkc string
	}{
		{"precomposed e acute stays", "\u00e9", "\u00e9", "\u00e9"},
		{"e plus acute composes", "e\u0301", "\u00e9", "\u00e9"},
		{"A plus ring above", "A\u030a", "\u00c5", "\u00c5"},
		{"angstrom sign singleton", "\u212b", "\u00c5", "\u00c5"},
		{"ohm sign singleton", "\u2126", "\u03a9", "\u03a9"},
		{"fullwidth, ideographic space", "\uff30\uff2f\uff2e\uff27\u3000\uff22\uff21\uff23\uff2b", "\uff30\uff2f\uff2e\uff27\u3000\uff22\uff21\uff23\uff2b", "PONG BACK"},
		{"fullwidth, ASCII space", "\uff30\uff2f\uff2e\uff27 \uff22\uff21\uff23\uff2b", "\uff30\uff2f\uff2e\uff27 \uff22\uff21\uff23\uff2b", "PONG BACK"},
		{"fullwidth domain", "\uff50\uff41\uff59\uff50\uff41\uff4c\uff0e\uff43\uff4f\uff4d", "\uff50\uff41\uff59\uff50\uff41\uff4c\uff0e\uff43\uff4f\uff4d", "paypal.com"},
		{"hangul jamo LVT", "\u1112\u1161\u11ab", "\ud55c", "\ud55c"},
		{"hangul jamo LV", "\u1112\u1161", "\ud558", "\ud558"},
		{"hangul syllable stays", "\ud55c", "\ud55c", "\ud55c"},
		{"hangul LV syllable plus T", "\uac00\u11a8", "\uac01", "\uac01"},
		{"hangul LVT plus T does not compose", "\uac01\u11a8", "\uac01\u11a8", "\uac01\u11a8"},
		{"hangul LV plus TBase does not compose", "\uac00\u11a7", "\uac00\u11a7", "\uac00\u11a7"},
		{"hangul V alone", "\u1161", "\u1161", "\u1161"},
		{"hangul T alone", "\u11a8", "\u11a8", "\u11a8"},
		{"hangul T then L", "\u11a8\u1100", "\u11a8\u1100", "\u11a8\u1100"},
		{"devanagari qa is excluded", "\u0958", "\u0915\u093c", "\u0915\u093c"},
		{"devanagari ka plus nukta stays", "\u0915\u093c", "\u0915\u093c", "\u0915\u093c"},
		{"hebrew presentation form excluded", "\ufb1d", "\u05d9\u05b4", "\u05d9\u05b4"},
		{"fi ligature", "\ufb01", "\ufb01", "fi"},
		{"no-break space", "a\u00a0b", "a\u00a0b", "a b"},
		{"em space", "a\u2003b", "a\u2003b", "a b"},
		{"superscript and subscript", "H\u2082O x\u00b2", "H\u2082O x\u00b2", "H2O x2"},
		{"circled letters", "\u24c5\u24d8\u24dd\u24d6", "\u24c5\u24d8\u24dd\u24d6", "Ping"},
		{"mathematical bold", "\U0001d400\U0001d41a", "\U0001d400\U0001d41a", "Aa"},
		{"reorders marks of different classes", "q\u0307\u0323", "q\u0323\u0307", "q\u0323\u0307"},
		{"keeps marks of equal class in order", "q\u0307\u0308", "q\u0307\u0308", "q\u0307\u0308"},
		{"UAX 15 long s with dot below and dot above", "\u1e9b\u0323", "\u1e9b\u0323", "\u1e69"},
		{"equal class blocks composition", "a\u0305\u0301", "a\u0305\u0301", "a\u0305\u0301"},
		{"lower class does not block", "a\u0323\u0302", "\u1ead", "\u1ead"},
		{"stacked composition", "a\u0302\u0301", "\u1ea5", "\u1ea5"},
		{"leading mark", "\u0301a", "\u0301a", "\u0301a"},
		{"emoji keycap and ZWJ sequence", "1\ufe0f\u20e3 \U0001f468\u200d\U0001f469", "1\ufe0f\u20e3 \U0001f468\u200d\U0001f469", "1\ufe0f\u20e3 \U0001f468\u200d\U0001f469"},
		{"empty", "", "", ""},
		{"ASCII", "hello world", "hello world", "hello world"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NFC(tt.in); got != tt.nfc {
				t.Errorf("NFC(%s) = %s, want %s", show(tt.in), show(got), show(tt.nfc))
			}
			if got := NFKC(tt.in); got != tt.nfkc {
				t.Errorf("NFKC(%s) = %s, want %s", show(tt.in), show(got), show(tt.nfkc))
			}
		})
	}
}

var sink string

func TestNoAllocationWhenAlreadyNormalized(t *testing.T) {
	for _, s := range []string{
		"hello world",
		"",
		"caf\u00e9 cr\u00e8me", // precomposed Latin
		"\u041f\u0440\u0438\u0432\u0435\u0442 \u0439", // Cyrillic with precomposed short i
		"\ud55c\uae00",                   // Hangul syllables
		"\u65e5\u672c\u8a9e",             // CJK
		"\u0645\u0631\u062d\u0628\u0627", // Arabic
		"\U0001f468\u200d\U0001f469",     // emoji ZWJ sequence
	} {
		for name, f := range map[string]func(string) string{"NFC": NFC, "NFKC": NFKC} {
			if n := testing.AllocsPerRun(100, func() { sink = f(s) }); n != 0 {
				t.Errorf("%s(%q) allocates %v times, want 0", name, s, n)
			}
			if got := f(s); got != s {
				t.Errorf("%s(%q) = %q, want it unchanged", name, s, got)
			}
		}
	}
}

func TestInvalidUTF8ReturnedUnchanged(t *testing.T) {
	for _, s := range []string{
		"\xff",
		"abc\xff",
		"e\u0301\xff",                // would compose if it were valid
		"\uff30\xc0\uff2f",           // would change under NFKC
		"\xed\xa0\x80",               // UTF-8 encoded surrogate
		"\xf4\x90\x80\x80",           // above U+10FFFF
		"\xe2\x82",                   // truncated
		"\xc0\xaf",                   // overlong
		"A\u030a\xe2\x82",            // truncated tail after a composable pair
		"\u1112\u1161\u11ab\xfe\xff", // Hangul jamo then garbage
	} {
		if got := NFC(s); got != s {
			t.Errorf("NFC(%q) = %q, want it unchanged", s, got)
		}
		if got := NFKC(s); got != s {
			t.Errorf("NFKC(%q) = %q, want it unchanged", s, got)
		}
	}
}

// The quick check must never report a string as normalized when the full
// algorithm would change it. Compare both over all pairs of a pool of runes
// that sits on every boundary of every table, and over triples of a smaller
// one.
func TestQuickCheckAgreesWithFullAlgorithm(t *testing.T) {
	seen := map[rune]bool{}
	var pool []rune
	add := func(rs ...rune) {
		for _, r := range rs {
			if !seen[r] && !(0xD800 <= r && r <= 0xDFFF) && r >= 0 && r <= 0x10FFFF {
				seen[r] = true
				pool = append(pool, r)
			}
		}
	}
	add('a', 'e', 'A', 'x', ' ', '\u00e9', 0x1100, 0x1112, 0x1161, 0x1175, 0x11a7, 0x11a8, 0x11c2, 0xac00, 0xac01, 0xd7a3)
	for _, e := range cccTable {
		add(e.lo, e.hi)
	}
	for _, e := range nfcUnsafe {
		add(e.lo-1, e.lo, e.hi, e.hi+1)
	}
	for _, e := range nfkcUnsafe {
		add(e.lo, e.hi)
	}
	for i, e := range compositions {
		if i%5 == 0 {
			add(e.first, e.second, e.result)
		}
	}

	stride := 1
	if testing.Short() {
		stride = 7
	}
	check := func(s string) {
		for _, compat := range []bool{false, true} {
			if isNormalized(s, compat) && rebuild(s, compat) != s {
				t.Fatalf("isNormalized(%s, compat=%v) is true but the full algorithm gives %s",
					show(s), compat, show(rebuild(s, compat)))
			}
		}
	}
	for i := 0; i < len(pool); i += stride {
		for _, b := range pool {
			check(string([]rune{pool[i], b}))
		}
	}
	small := pool
	if len(small) > 70 {
		small = pool[:70]
	}
	for _, a := range small {
		for _, b := range small {
			for _, c := range small {
				check(string([]rune{a, b, c}))
			}
		}
	}
	t.Logf("checked pairs over %d runes and triples over %d", len(pool), len(small))
}

// The binary searches rely on every table being sorted and well formed.
func TestTablesAreWellFormed(t *testing.T) {
	prevHi := rune(-1)
	for i, e := range cccTable {
		if e.lo > e.hi || e.lo <= prevHi || e.cc == 0 {
			t.Fatalf("cccTable[%d] = %+v is out of order or empty", i, e)
		}
		prevHi = e.hi
	}
	for name, ranges := range map[string][]runeRange{"nfcUnsafe": nfcUnsafe, "nfkcUnsafe": nfkcUnsafe} {
		prevHi := rune(-1)
		for i, e := range ranges {
			if e.lo > e.hi || e.lo <= prevHi {
				t.Fatalf("%s[%d] = %+v is out of order", name, i, e)
			}
			prevHi = e.hi
		}
	}
	for name, table := range map[string][]decompEntry{"canonDecomps": canonDecomps, "compatDecomps": compatDecomps} {
		prev := rune(-1)
		for i, e := range table {
			if e.r <= prev || e.n == 0 || int(e.off)+int(e.n) > len(decompRunes) {
				t.Fatalf("%s[%d] = %+v is out of order or out of bounds", name, i, e)
			}
			if sBase <= e.r && e.r < sBase+sCount {
				t.Fatalf("%s[%d] lists Hangul syllable %U, which is algorithmic", name, i, e.r)
			}
			prev = e.r
		}
	}
	for i, e := range compositions {
		if i > 0 {
			p := compositions[i-1]
			if e.first < p.first || e.first == p.first && e.second <= p.second {
				t.Fatalf("compositions[%d] = %+v is out of order", i, e)
			}
		}
		if e.second < minComposeSecond {
			t.Fatalf("compositions[%d] = %+v is below minComposeSecond", i, e)
		}
	}
}

func TestConcurrentUse(t *testing.T) {
	g := loadGolden(t)
	cases := g.sequences
	if len(cases) > 2000 {
		cases = cases[:2000]
	}
	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := range cases {
				c := cases[(i+w*251)%len(cases)]
				if NFC(c.in) != c.nfc || NFKC(c.in) != c.nfkc {
					t.Errorf("concurrent result differs for %s", show(c.in))
					return
				}
			}
		}(w)
	}
	wg.Wait()
}

func BenchmarkLabelASCII(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sink = NFKC("pingroom-launch-team-2026")
	}
}

// A 26-rune label that needs the full algorithm: fullwidth letters, a
// ligature and a decomposed accent.
func BenchmarkLabelNeedsWork(b *testing.B) {
	const label = "\uff30\uff49\uff4e\uff47 \ufb01nd Cafe\u0301 \uff32oom \u2460\u2461\u2462\uff01"
	for i := 0; i < b.N; i++ {
		sink = NFKC(label)
	}
}

func BenchmarkLabelAlreadyNFC(b *testing.B) {
	const label = "Caf\u00e9 \u00c5ngstr\u00f6m \u041f\u0440\u0438\u0432\u0435\u0442 \u0645\u0631\u062d\u0628\u0627"
	for i := 0; i < b.N; i++ {
		sink = NFC(label)
	}
}
