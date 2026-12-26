package xtext

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// Normalization matters for the count: "é" may arrive as one character or as "e" and an accent, and a
// Korean syllable as one character of weight 2 or as three letters. golang.org/x/text would do the same,
// but nothing else here needs it.

type normTables struct {
	split map[rune][2]rune
	join  map[[2]rune]rune
	class map[rune]uint8
}

var normalization = func() normTables {
	t := normTables{split: map[rune][2]rune{}, join: map[[2]rune]rune{}, class: map[rune]uint8{}}
	d := []rune(decompositions)
	for i := 0; i+3 < len(d); i += 4 {
		pair := [2]rune{d[i+1], d[i+2]}
		t.split[d[i]] = pair
		if d[i+3] == '+' {
			t.join[pair] = d[i]
		}
	}
	c := []rune(combining)
	for i := 0; i+2 < len(c); i += 3 {
		for r := c[i]; r <= c[i+1]; r++ {
			t.class[r] = uint8(c[i+2])
		}
	}
	return t
}()

// Hangul syllables are composed by arithmetic (Unicode Standard, section 3.12).
const (
	hangulS, hangulL, hangulV, hangulT = 0xAC00, 0x1100, 0x1161, 0x11A7
	hangulLs, hangulVs, hangulTs       = 19, 21, 28
	hangulCount                        = hangulLs * hangulVs * hangulTs
)

// nfc returns s in Unicode normalization form C, except that CJK compatibility ideographs stay as they
// are: they weigh the same either way.
func nfc(s string) string {
	if strings.IndexFunc(s, func(r rune) bool { return r >= 0x300 }) < 0 {
		return s // nothing below combines
	}
	t := normalization
	out := make([]rune, 0, utf8.RuneCountInString(s))
	for _, r := range s {
		out = t.decompose(out, r)
	}
	// Combining characters after the same base are ordered by class.
	for i := 0; i < len(out); i++ {
		start := i
		for i < len(out) && t.class[out[i]] != 0 {
			i++
		}
		if run := out[start:i]; len(run) > 1 {
			sort.SliceStable(run, func(a, b int) bool { return t.class[run[a]] < t.class[run[b]] })
		}
	}
	return string(t.compose(out))
}

func (t normTables) decompose(out []rune, r rune) []rune {
	if s := r - hangulS; s >= 0 && s < hangulCount {
		out = append(out, hangulL+s/(hangulVs*hangulTs), hangulV+s%(hangulVs*hangulTs)/hangulTs)
		if s%hangulTs != 0 {
			out = append(out, hangulT+s%hangulTs)
		}
		return out
	}
	p, ok := t.split[r]
	if !ok {
		return append(out, r)
	}
	out = t.decompose(out, p[0])
	if p[1] != 0 {
		out = t.decompose(out, p[1])
	}
	return out
}

func (t normTables) compose(in []rune) []rune {
	out := in[:0]
	base := -1       // index in out of the character others can join
	last := uint8(0) // class of the character before this one
	for _, r := range in {
		class := t.class[r]
		// A character joins the base unless one of the same or a higher class stands between them.
		if base >= 0 && (base == len(out)-1 || last != 0 && last < class) {
			if c, ok := t.pair(out[base], r); ok {
				out[base] = c
				continue
			}
		}
		if class == 0 {
			base = len(out)
		}
		last = class
		out = append(out, r)
	}
	return out
}

func (t normTables) pair(a, b rune) (rune, bool) {
	if l, v := a-hangulL, b-hangulV; l >= 0 && l < hangulLs && v >= 0 && v < hangulVs {
		return hangulS + (l*hangulVs+v)*hangulTs, true
	}
	if s, x := a-hangulS, b-hangulT; s >= 0 && s < hangulCount && s%hangulTs == 0 && x > 0 && x < hangulTs {
		return a + x, true
	}
	c, ok := t.join[[2]rune{a, b}]
	return c, ok
}
