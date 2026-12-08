package suggest

import (
	"context"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/catalog"
)

const noMatchExplanation = "No catalog item matched. Pick one from the catalog."

// nameTriggers introduce the value of a pattern text field ("named x").
var nameTriggers = []string{"named", "called", "name"}

// shortUnits are the abbreviations accepted next to a number, longest first
// within a unit so that "hrs" is read whole and not as "h" followed by "rs".
var shortUnits = map[string][]string{
	"days":  {"d"},
	"hours": {"hrs", "hr", "h"},
}

type choice struct {
	phrase string // lowercased option or alias
	runes  int
	value  string // canonical option
}

type fieldMatcher struct {
	field   catalog.Field
	choices []choice       // enum
	intRe   *regexp.Regexp // int, built from the unit
	patRe   *regexp.Regexp // text with a pattern
}

type keyword struct {
	shown string // as written in the catalog
	lower string
}

type offlineItem struct {
	item     catalog.Item
	keywords []keyword
	fields   []fieldMatcher
}

// Offline is the keyword matcher. Everything it needs is built in NewOffline
// and never changed afterwards, so one value is safe for concurrent use.
type Offline struct {
	items []offlineItem
}

// NewOffline builds the matcher from the catalog's keywords, options and aliases.
func NewOffline(c *catalog.Catalog) *Offline {
	o := &Offline{items: make([]offlineItem, 0, len(c.Items))}
	for _, it := range c.Items {
		oi := offlineItem{item: it}
		for _, k := range it.Keywords {
			oi.keywords = append(oi.keywords, keyword{shown: k, lower: strings.ToLower(k)})
		}
		for _, f := range it.Fields {
			oi.fields = append(oi.fields, newFieldMatcher(f))
		}
		o.items = append(o.items, oi)
	}
	return o
}

func newFieldMatcher(f catalog.Field) fieldMatcher {
	m := fieldMatcher{field: f}
	switch f.Type {
	case catalog.TypeEnum:
		seen := map[string]bool{}
		add := func(phrase, value string) {
			phrase = strings.ToLower(strings.TrimSpace(phrase))
			if phrase == "" || seen[phrase] {
				return
			}
			seen[phrase] = true
			m.choices = append(m.choices, choice{phrase: phrase, runes: utf8.RuneCountInString(phrase), value: value})
		}
		for _, opt := range f.Options {
			add(opt, opt)
		}
		aliases := make([]string, 0, len(f.Aliases))
		for a := range f.Aliases {
			aliases = append(aliases, a)
		}
		sort.Strings(aliases) // a fixed order, whatever the map iteration order
		for _, a := range aliases {
			add(a, f.Aliases[a])
		}
	case catalog.TypeInt:
		if f.Unit != "" {
			m.intRe = intRegexp(strings.ToLower(f.Unit))
		}
	case catalog.TypeText:
		if f.Pattern != "" {
			if re, err := regexp.Compile(f.Pattern); err == nil {
				m.patRe = re
			}
		}
	}
	return m
}

// intRegexp matches "<digits> <unit>", the unit without its plural s, or a
// short form, longest alternative first.
func intRegexp(unit string) *regexp.Regexp {
	alts := []string{unit, strings.TrimSuffix(unit, "s")}
	alts = append(alts, shortUnits[unit]...)
	seen := map[string]bool{}
	uniq := alts[:0:0]
	for _, a := range alts {
		if a != "" && !seen[a] {
			seen[a] = true
			uniq = append(uniq, regexp.QuoteMeta(a))
		}
	}
	sort.SliceStable(uniq, func(i, j int) bool { return len(uniq[i]) > len(uniq[j]) })
	return regexp.MustCompile(`(\d+)\s*(` + strings.Join(uniq, "|") + `)`)
}

// Suggest implements Suggester. It does not use ctx: it never blocks.
func (o *Offline) Suggest(_ context.Context, text string) Result {
	trimmed := strings.TrimSpace(strings.ToValidUTF8(text, "�"))
	if trimmed == "" {
		return noMatch()
	}
	lower := strings.ToLower(trimmed)

	best, bestHits := -1, []string(nil)
	for i, it := range o.items {
		hits := it.hits(lower)
		if len(hits) > len(bestHits) { // a tie keeps the earlier catalog item
			best, bestHits = i, hits
		}
	}
	if best < 0 {
		return noMatch()
	}
	it := o.items[best]
	return Result{
		CatalogItemID: it.item.ID,
		Fields:        it.extract(trimmed, lower),
		Confidence:    math.Min(0.9, 0.3+0.2*float64(len(bestHits))),
		Explanation:   "Matched keywords: " + strings.Join(bestHits, ", ") + ".",
		Source:        SourceOffline,
	}
}

func noMatch() Result {
	return Result{Fields: map[string]any{}, Explanation: noMatchExplanation, Source: SourceOffline}
}

// hits lists the item's keywords found in lower, in catalog order.
func (it offlineItem) hits(lower string) []string {
	var out []string
	for _, k := range it.keywords {
		if k.lower == "" {
			continue
		}
		if _, ok := findPhrase(lower, k.lower); ok {
			out = append(out, k.shown)
		}
	}
	return out
}

// extract fills the item's fields from the text: original is the trimmed text
// in its original case, lower its lowercased copy. The result is normalized
// and holds only values that pass partial validation.
func (it offlineItem) extract(original, lower string) map[string]any {
	fields := map[string]any{}
	for _, m := range it.fields {
		switch m.field.Type {
		case catalog.TypeEnum:
			if v, ok := m.enumValue(lower); ok {
				fields[m.field.Name] = v
			}
		case catalog.TypeInt:
			if v, ok := m.intValue(lower); ok {
				fields[m.field.Name] = v
			}
		case catalog.TypeText:
			switch {
			case m.field.Name == it.item.FreeTextField:
				fields[m.field.Name] = cutRunes(original, m.field.MaxLength)
			case m.patRe != nil:
				if v, ok := m.patternValue(lower); ok {
					fields[m.field.Name] = v
				}
			}
		}
	}
	fields = it.item.Normalize(fields)
	for name := range it.item.ValidatePartial(fields) {
		delete(fields, name)
	}
	return fields
}

// enumValue picks the longest option or alias in the text; on equal length the
// one that starts first, then the alphabetically smaller phrase.
func (m fieldMatcher) enumValue(lower string) (string, bool) {
	var best choice
	bestStart, found := 0, false
	for _, c := range m.choices {
		start, ok := findPhrase(lower, c.phrase)
		if !ok {
			continue
		}
		better := !found ||
			c.runes > best.runes ||
			(c.runes == best.runes && (start < bestStart ||
				(start == bestStart && c.phrase < best.phrase)))
		if better {
			best, bestStart, found = c, start, true
		}
	}
	return best.value, found
}

// intValue takes the first "<number> <unit>" in the text. The number must not
// continue a longer one ("2.5 hours" has no whole number of hours).
func (m fieldMatcher) intValue(lower string) (int, bool) {
	if m.intRe == nil {
		return 0, false
	}
	for _, loc := range m.intRe.FindAllStringSubmatchIndex(lower, -1) {
		digitsStart, end := loc[2], loc[1]
		if digitsStart > 0 {
			r, _ := utf8.DecodeLastRuneInString(lower[:digitsStart])
			if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == ',' {
				continue
			}
		}
		if !boundaryAfter(lower, end) {
			continue
		}
		n, err := strconv.Atoi(lower[loc[2]:loc[3]])
		if err != nil {
			return 0, false
		}
		return n, true
	}
	return 0, false
}

// patternValue reads the token after "named", "called" or "name" and returns
// the first one that matches the field's pattern.
func (m fieldMatcher) patternValue(lower string) (string, bool) {
	var ends []int
	for _, trig := range nameTriggers {
		for _, p := range allPhrases(lower, trig) {
			ends = append(ends, p+len(trig))
		}
	}
	sort.Ints(ends)
	for _, end := range ends {
		if tok := tokenAfter(lower, end); tok != "" && m.patRe.MatchString(tok) {
			return tok, true
		}
	}
	return "", false
}

// tokenAfter is the next whitespace-delimited token after s[end:], skipping
// one ":" or "=", without surrounding quotes or trailing punctuation.
func tokenAfter(s string, end int) string {
	rest := strings.TrimLeftFunc(s[end:], unicode.IsSpace)
	if strings.HasPrefix(rest, ":") || strings.HasPrefix(rest, "=") {
		rest = strings.TrimLeftFunc(rest[1:], unicode.IsSpace)
	}
	if i := strings.IndexFunc(rest, unicode.IsSpace); i >= 0 {
		rest = rest[:i]
	}
	rest = strings.TrimLeftFunc(rest, isOpening)
	return strings.TrimRightFunc(rest, isClosing)
}

func isOpening(r rune) bool {
	return strings.ContainsRune("\"'`“”‘’([{", r)
}

func isClosing(r rune) bool {
	return strings.ContainsRune("\"'`“”‘’)]}.,;:!?", r)
}

// cutRunes keeps at most max code points of s; nothing is appended.
func cutRunes(s string, max *int) string {
	if max == nil {
		return s
	}
	n := 0
	for i := range s {
		if n == *max {
			return s[:i]
		}
		n++
	}
	return s
}

// findPhrase returns the start of the first occurrence of phrase in s that
// sits on word boundaries.
func findPhrase(s, phrase string) (int, bool) {
	p := allPhrases(s, phrase)
	if len(p) == 0 {
		return 0, false
	}
	return p[0], true
}

// allPhrases returns the start of every occurrence of phrase in s that sits
// on word boundaries, in text order.
//
// Before a match the previous character must not be a letter, a digit, a
// hyphen or an apostrophe; after it the next must not be a letter, a digit or
// a hyphen. So the "m" of "I'm" is not a size and "non-prod" is not production,
// while "checkout-api's" still ends the name checkout-api.
func allPhrases(s, phrase string) []int {
	var out []int
	for off := 0; off < len(s); {
		k := strings.Index(s[off:], phrase)
		if k < 0 {
			break
		}
		start := off + k
		if boundaryBefore(s, start) && boundaryAfter(s, start+len(phrase)) {
			out = append(out, start)
		}
		_, size := utf8.DecodeRuneInString(s[start:])
		off = start + size
	}
	return out
}

func boundaryBefore(s string, i int) bool {
	if i <= 0 {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(s[:i])
	return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '\'' || r == '’')
}

func boundaryAfter(s string, i int) bool {
	if i >= len(s) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(s[i:])
	return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-')
}
