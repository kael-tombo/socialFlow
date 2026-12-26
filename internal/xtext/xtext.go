// Package xtext counts the length of a post the way X does, so a post X would refuse as too long is
// refused before any part of its thread is live.
//
// It follows X's published counter, twitter-text 3.1.0 with configuration version 3 (Copyright 2018
// Twitter, Inc., Apache License 2.0), including how it recognises links. The tests compare it with
// answers recorded from that package. X can change its rules without notice; X has the last word.
package xtext

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	linkWeight  = 23 // X replaces every link with a t.co link of this length
	emojiWeight = 2  // however many code points the emoji is made of

	maxURL     = 4096 // longer URLs are not links to X
	maxTcoSlug = 40
	maxLabel   = 63 // of a domain name, punycode encoded

	// Twelve of the longest links fill a post, so text beyond this many UTF-16 units is far over the
	// limit whatever it holds. Links are not looked for in it, which bounds the work a request can cause.
	maxLinkScan = 50_000
)

// Length returns the weighted length of s: 1 for Latin and most other alphabets, 2 for Chinese,
// Japanese, Korean, emoji and other symbols, 23 for a link. s is normalized (NFC) first, as X does.
func Length(s string) int {
	s = nfc(s)
	links := findLinks(s)
	emoji := emojiRegexp.FindAllStringIndex(s, -1)
	total := 0
	unit := 0 // position in UTF-16 units, which is how links are indexed
	for i := 0; i < len(s); {
		for len(emoji) > 0 && emoji[0][0] < i {
			emoji = emoji[1:] // began inside a link
		}
		end := i
		if n, ok := links[unit]; ok {
			total += linkWeight
			for stop := unit + n; unit < stop && end < len(s); {
				end, unit = next(s, end, unit)
			}
		} else if len(emoji) > 0 && emoji[0][0] == i {
			total += emojiWeight
			for end < emoji[0][1] {
				end, unit = next(s, end, unit)
			}
		} else {
			r, _ := utf8.DecodeRuneInString(s[i:])
			total += weight(r)
			end, unit = next(s, end, unit)
		}
		i = end
	}
	return total
}

func next(s string, i, unit int) (int, int) {
	r, size := utf8.DecodeRuneInString(s[i:])
	if r > 0xFFFF {
		unit++
	}
	return i + size, unit + 1
}

func weight(r rune) int {
	if r <= 4351 || r >= 8192 && r <= 8205 || r >= 8208 && r <= 8223 || r >= 8242 && r <= 8247 {
		return 1
	}
	return 2
}

var emojiRegexp = regexp.MustCompile(emojiPattern)

// ───────── links ─────────

// X's own expression needs lookahead, which Go's regexp does not have, so the domain is matched by
// hand and only the path and query use expressions. Positions are UTF-16 units, as in X's code.

// Letters allowed in a path or an ASCII domain besides a-z. The odd ones out are the other case of a
// letter in X's list, which it matches ignoring case.
const accents = `\x{C0}-\x{D6}\x{D8}-\x{F6}\x{F8}-\x{24F}\x{253}\x{254}\x{256}\x{257}\x{259}\x{25B}\x{260}\x{263}\x{268}\x{269}` +
	`\x{26F}\x{272}\x{275}\x{280}\x{283}\x{288}-\x{28C}\x{292}\x{2BB}\x{300}-\x{36F}\x{399}\x{3B9}\x{1E00}-\x{1EFF}\x{1FBE}` +
	`\x{2C65}\x{2C66}\x{2C7E}\x{2C7F}\x{A7DC}`

const (
	cyrillic  = `\x{400}-\x{4FF}\x{1C80}-\x{1C87}`
	pathChar  = `[a-zA-Z0-9!*';:=+,.$/%#\[\]\-\x{2013}_~@|&` + cyrillic + accents + `]`
	parens    = `\((?:` + pathChar + `+|` + pathChar + `*\(` + pathChar + `+\)` + pathChar + `*)\)`
	pathEnd   = `(?:[+\-a-zA-Z0-9=_#/` + cyrillic + accents + `]|` + parens + `)`
	path      = `/(?:` + pathChar + `*(?:` + parens + pathChar + `*)*` + pathEnd + `|@` + pathChar + `+/)*`
	query     = `\?[a-zA-Z0-9!?*'@();:&=+$/%#\[\]\-_.,~|]*[a-zA-Z0-9\-_&=#/]`
	wordStart = `^(?:[\-a-zA-Z0-9` + accents + `])`
)

var (
	pathRegexp   = regexp.MustCompile(`^` + path)
	queryRegexp  = regexp.MustCompile(`^` + query)
	tcoRegexp    = regexp.MustCompile(`^[hH][tT][tT][pP][sS]?://[tT]\.[cC][oO]/([a-zA-Z0-9]+)(?:` + query + `)?`)
	accentRegexp = regexp.MustCompile(wordStart)
)

type linkFinder struct {
	s     string
	units []uint16
	bytes []int // byte offset in s of each unit

	// For each unit, the first one from there on that cannot be in a domain label, that cannot be in an
	// ASCII label, and that is an underscore. With these and names, long text takes linear time.
	labelEnd, asciiEnd, underscore []int
	names                          map[nameKey]int
}

type nameKey struct {
	at, limit int
	ascii     bool
	afterName bool
}

// findLinks returns the length of every link in s by its start.
func findLinks(s string) map[int]int {
	links := map[int]int{}
	if !strings.Contains(s, ".") || len(s) > 3*maxLinkScan {
		return links
	}
	f := &linkFinder{s: s, names: map[nameKey]int{}}
	for i, r := range s {
		f.units, f.bytes = append(f.units, utf16Units(r)...), append(f.bytes, i)
		if r > 0xFFFF {
			f.bytes = append(f.bytes, i)
		}
	}
	f.bytes = append(f.bytes, len(s))
	if len(f.units) > maxLinkScan {
		return links
	}
	f.indexLabels()
	for i := 0; i < len(f.units); {
		end := 0
		if mayPrecede(f.units[i]) {
			end = f.link(i+1, links)
		}
		if end == 0 && i == 0 {
			end = f.link(0, links)
		}
		if end == 0 {
			end = i + 1
		}
		i = end
	}
	return links
}

func (f *linkFinder) indexLabels() {
	n := len(f.units)
	f.labelEnd, f.asciiEnd, f.underscore = make([]int, n+1), make([]int, n+1), make([]int, n+1)
	f.labelEnd[n], f.asciiEnd[n], f.underscore[n] = n, n, n
	for i := n - 1; i >= 0; i-- {
		u := f.units[i]
		f.labelEnd[i], f.asciiEnd[i], f.underscore[i] = i, i, i
		if isDomainChar(u) || u == '-' || u == '_' {
			f.labelEnd[i] = f.labelEnd[i+1]
		}
		if isASCIILabel(u) {
			f.asciiEnd[i] = f.asciiEnd[i+1]
		}
		if u != '_' {
			f.underscore[i] = f.underscore[i+1]
		}
	}
}

func utf16Units(r rune) []uint16 {
	if r <= 0xFFFF {
		return []uint16{uint16(r)}
	}
	hi, lo := utf16.EncodeRune(r)
	return []uint16{uint16(hi), uint16(lo)}
}

// link adds the links of the URL starting at start, if there is one, and returns where the URL ends.
// A URL that X does not link still ends the search there.
func (f *linkFinder) link(start int, links map[int]int) int {
	from := start + f.protocol(start)
	domainEnd := f.domain(from, len(f.units), false)
	if domainEnd == 0 {
		return 0
	}
	end := domainEnd
	if end < len(f.units) && f.units[end] == ':' {
		port := end + 1
		for port < len(f.units) && isDigit(f.units[port]) {
			port++
		}
		if port > end+1 {
			end = port
		}
	}
	// Paths and queries hold no surrogates, so a rune is a unit.
	rest := f.s[f.bytes[end]:]
	pathLen := utf8.RuneCountInString(pathRegexp.FindString(rest))
	end += pathLen
	end += len(queryRegexp.FindString(f.s[f.bytes[end]:]))

	protocol := from - start
	if protocol == 0 {
		protocol = len("https://")
	}
	if protocol+end-start > maxURL || !f.validDomain(from, domainEnd) {
		return end
	}
	if from > start {
		length := end - start
		if m := tcoRegexp.FindStringSubmatch(f.s[f.bytes[start]:f.bytes[end]]); m != nil {
			if len(m[1]) > maxTcoSlug {
				return end
			}
			length = len(m[0])
		}
		links[start] = length
		return end
	}

	// Without a protocol only the ASCII parts of the domain are links, and not after these.
	if start > 0 && strings.ContainsRune("-_./", rune(f.units[start-1])) {
		return end
	}
	last, lastEnd := -1, 0
	for i := from; i < domainEnd; {
		e := f.domain(i, domainEnd, true)
		if e == 0 {
			i++
			continue
		}
		links[i] = e - i
		last, lastEnd = i, e
		i = e
	}
	if last >= 0 && pathLen > 0 {
		links[last] = lastEnd - last + end - domainEnd
	}
	return end
}

// protocol returns the length of "http://" or "https://" at i, or 0.
func (f *linkFinder) protocol(i int) int {
	for _, p := range []string{"http://", "https://"} {
		if i+len(p) <= len(f.units) && strings.EqualFold(string(utf16.Decode(f.units[i:i+len(p)])), p) {
			return len(p)
		}
	}
	return 0
}

// domain returns where the longest domain name starting at i ends, or 0. ascii limits it to the
// letters X accepts in a link without a protocol.
func (f *linkFinder) domain(i, limit int, ascii bool) int {
	return f.name(nameKey{at: i, limit: limit, ascii: ascii})
}

// name does the work of domain from any label on. afterName means the label before may stand directly
// before a top-level domain.
func (f *linkFinder) name(k nameKey) int {
	if best, ok := f.names[k]; ok {
		return best
	}
	end := f.labelEnd[k.at]
	if k.ascii {
		end = f.asciiEnd[k.at]
	}
	best := 0
	if end > k.at && end < k.limit && f.units[end] == '.' && (k.ascii || isDomainChar(f.units[k.at]) && isDomainChar(f.units[end-1])) {
		best = f.name(nameKey{at: end + 1, limit: k.limit, ascii: k.ascii, afterName: f.underscore[k.at] >= end})
	}
	if best == 0 && k.afterName {
		best = f.findTLD(k.at, k.limit)
	}
	f.names[k] = best
	return best
}

// findTLD returns where the top-level domain at i ends, or 0 when there is none.
func (f *linkFinder) findTLD(i, limit int) int {
	if i >= limit {
		return 0
	}
	// boundary: what may follow a top-level domain.
	boundary := func(end int) bool {
		return end >= limit || !isAlnum(f.units[end]) && f.units[end] != '@' && f.units[end] != '+' && f.units[end] != '-'
	}
	if f.units[i] < utf8.RuneSelf {
		end := i
		for end < limit && (isAlnum(f.units[end]) || f.units[end] == '-') {
			end++
		}
		word := strings.ToLower(string(utf16.Decode(f.units[i:end])))
		if topLevelDomains.ascii[word] && boundary(end) || strings.HasPrefix(word, "xn--") && len(word) > len("xn--") {
			return end
		}
		return 0
	}
	for _, word := range topLevelDomains.other {
		end := i + len(word)
		if end <= limit && equalFold(f.units[i:end], word) && boundary(end) {
			return end
		}
	}
	return 0
}

func equalFold(a, b []uint16) bool {
	for i := range a {
		if a[i] != b[i] && unicode.ToUpper(rune(a[i])) != unicode.ToUpper(rune(b[i])) {
			return false
		}
	}
	return true
}

type tldList struct {
	ascii map[string]bool
	other [][]uint16 // in X's order: the first match wins
}

var topLevelDomains = func() tldList {
	t := tldList{ascii: map[string]bool{}}
	for _, w := range strings.Fields(gTLDs + " " + ccTLDs) {
		if w[0] < utf8.RuneSelf {
			t.ascii[w] = true
		} else {
			t.other = append(t.other, utf16.Encode([]rune(w)))
		}
	}
	return t
}()

// validDomain checks what the expression does not: label lengths, and that a domain written in
// punycode is ASCII.
func (f *linkFinder) validDomain(from, to int) bool {
	units := f.units[from:to]
	if strings.HasPrefix(string(utf16.Decode(units)), "xn--") {
		found := false
		for i := from; i < to && !found; i++ {
			found = f.domain(i, to, true) > 0
		}
		if !found {
			return false
		}
	}
	for start := 0; start <= len(units); {
		end := start
		for end < len(units) && units[end] != '.' {
			end++
		}
		if n := encodedLabelLength(units[start:end]); n < 1 || n > maxLabel {
			return false
		}
		start = end + 1
	}
	return true
}

func isDigit(u uint16) bool { return u >= '0' && u <= '9' }

func isAlnum(u uint16) bool { return isDigit(u) || u >= 'a' && u <= 'z' || u >= 'A' && u <= 'Z' }

func isASCIILabel(u uint16) bool {
	return isAlnum(u) || u == '-' || u >= 0xC0 && accentRegexp.MatchString(string(rune(u)))
}

func isInvalid(u uint16) bool { return u == 0xFFFE || u == 0xFEFF || u == 0xFFFF }

// mayPrecede reports whether a link can start right after u.
func mayPrecede(u uint16) bool {
	return !isAlnum(u) && u != '@' && u != 0xFF20 && u != '$' && u != '#' && u != 0xFF03 && !isInvalid(u)
}

// isDomainChar is everything but punctuation, spaces and direction marks. Letters of any script count.
func isDomainChar(u uint16) bool {
	if u < utf8.RuneSelf {
		return !strings.ContainsRune("!'#%&()*+,\\-./:;<=>?@[]^_{|}~$ \t\n\v\f\r", rune(u))
	}
	space := u == 0x85 || u == 0xA0 || u == 0x1680 || u == 0x180E || u >= 0x2000 && u <= 0x200A || u == 0x2028 || u == 0x2029 ||
		u == 0x202F || u == 0x205F || u == 0x3000
	direction := u >= 0x202A && u <= 0x202E || u == 0x061C || u == 0x200E || u == 0x200F || u >= 0x2066 && u <= 0x2069
	return !space && !direction && !isInvalid(u)
}

// encodedLabelLength is the length of a domain label once punycode encoded (RFC 3492). Full stops of
// other scripts separate labels there, but X measures the whole.
func encodedLabelLength(units []uint16) int {
	total, start := 0, 0
	for i := 0; i <= len(units); i++ {
		if i == len(units) || units[i] == 0x3002 || units[i] == 0xFF0E || units[i] == 0xFF61 {
			total += punycodeLength(units[start:i])
			start = i + 1
			if i < len(units) {
				total++
			}
		}
	}
	return total
}

func punycodeLength(units []uint16) int {
	const base, tMin, tMax, skew, damp = 36, 1, 26, 38, 700
	runes := make([]int, 0, len(units))
	basic := 0
	for i := 0; i < len(units); i++ {
		r := rune(units[i])
		if i+1 < len(units) {
			if pair := utf16.DecodeRune(r, rune(units[i+1])); pair != utf8.RuneError {
				r = pair
				i++
			}
		}
		if r < utf8.RuneSelf {
			basic++
		}
		runes = append(runes, int(r))
	}
	if basic == len(runes) {
		return basic
	}
	length := len("xn--") + basic
	if basic > 0 {
		length++ // the delimiter
	}
	if length+len(runes)-basic > maxLabel {
		return maxLabel + 1 // at least a digit each: too long already
	}
	n, delta, bias, handled := 128, 0, 72, basic
	for handled < len(runes) {
		m := int(unicode.MaxRune) + 1
		for _, r := range runes {
			if r >= n && r < m {
				m = r
			}
		}
		delta += (m - n) * (handled + 1)
		n = m
		for _, r := range runes {
			if r < n {
				delta++
			}
			if r != n {
				continue
			}
			q := delta
			for k := base; ; k += base {
				t := k - bias
				if t < tMin {
					t = tMin
				} else if t > tMax {
					t = tMax
				}
				length++
				if q < t {
					break
				}
				q = (q - t) / (base - t)
			}
			// Adapt the bias.
			if handled == basic {
				delta /= damp
			} else {
				delta /= 2
			}
			delta += delta / (handled + 1)
			k := 0
			for ; delta > (base-tMin)*tMax/2; k += base {
				delta /= base - tMin
			}
			bias = k + (base-tMin+1)*delta/(delta+skew)
			delta = 0
			handled++
		}
		delta++
		n++
	}
	return length
}
