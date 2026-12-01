// Package moderation is the metadata term check (issue #372; ADR-0012
// "Kötüye kullanım tespiti", ADR-0047; project document 06-moderasyon §2).
//
// A tayfa's name and description and an event's title and description are
// checked against the term list (moderation_terms) when they are written.
// A match never blocks the write: it opens (or adds to) the target's flag
// in moderation_flags, which the platform panel reviews. The one place a
// flag shows is Keşfet: an event with an open flag, or of a tayfa with one,
// is not listed until the panel decides (discover_event_visible, ADR-0033
// §4).
//
// The term list is never written to a log, an audit record or an error,
// and a flag keeps no copy of the text: the panel shows the target's
// current text. Terms are kept in their normalized form (Normalize) and
// match either as a whole word (MatchWord; a sequence of words for a term
// of several words) or anywhere in the text (MatchContains). There are no
// patterns (platform owner's decision, 2026-12-01).
package moderation

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/murattarslan-dev/tayfam-api/internal/core/store"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// Match kinds (moderation_terms.match).
const (
	MatchWord     = "word"
	MatchContains = "contains"
)

// Categories (moderation_terms.category, moderation_flags.categories).
const (
	CategoryGambling = "gambling"
	CategoryDrugs    = "drugs"
	CategorySexual   = "sexual"
	CategoryWeapons  = "weapons"
	CategoryOther    = "other"
)

// Categories lists every category in the panel's order.
var Categories = []string{CategoryGambling, CategoryDrugs, CategorySexual, CategoryWeapons, CategoryOther}

// Term limits (moderation_terms_term).
const (
	TermMin = 2
	TermMax = 64
)

// Term is an entry of the term list.
type Term struct {
	ID       id.ID
	Term     string // normalized
	Match    string
	Category string
}

// ValidMatch reports whether m is a match kind.
func ValidMatch(m string) bool { return m == MatchWord || m == MatchContains }

// ValidCategory reports whether c is a category.
func ValidCategory(c string) bool { return slices.Contains(Categories, c) }

// fold maps letters to the matching alphabet: Turkish and other Latin
// letters with marks to their base letter, a few Cyrillic look-alikes to
// Latin, and the digits and symbols written for letters (0→o, 1→i, 3→e,
// 4→a, 5→s, @→a). It runs after Turkish lower-casing.
var fold = map[rune]rune{
	'ç': 'c', 'ğ': 'g', 'ı': 'i', 'ö': 'o', 'ş': 's', 'ü': 'u',
	'à': 'a', 'á': 'a', 'â': 'a', 'ã': 'a', 'ä': 'a', 'å': 'a',
	'è': 'e', 'é': 'e', 'ê': 'e', 'ë': 'e',
	'ì': 'i', 'í': 'i', 'î': 'i', 'ï': 'i',
	'ò': 'o', 'ó': 'o', 'ô': 'o', 'õ': 'o',
	'ù': 'u', 'ú': 'u', 'û': 'u',
	'ñ': 'n', 'ý': 'y', 'ÿ': 'y',
	// Cyrillic letters that look like Latin ones.
	'а': 'a', 'е': 'e', 'о': 'o', 'р': 'p', 'с': 'c', 'х': 'x', 'у': 'y', 'і': 'i',
	'0': 'o', '1': 'i', '3': 'e', '4': 'a', '5': 's', '@': 'a',
}

// words splits s into its normalized words: Turkish lower case, letters
// folded (fold), invisible format characters and combining marks dropped,
// every other character a word boundary, repeated letters reduced to one,
// and a run of one-letter words (letters written apart) joined into one
// word.
func words(s string) []string {
	s = strings.ToLowerSpecial(unicode.TurkishCase, s)
	var (
		out []string
		cur []rune
	)
	flush := func() {
		if len(cur) > 0 {
			out = append(out, string(cur))
			cur = cur[:0]
		}
	}
	for _, r := range s {
		if f, ok := fold[r]; ok {
			r = f
		}
		switch {
		case unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Mn, r):
			// Zero-width characters and combining marks split nothing.
			continue
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || unicode.IsLetter(r):
			if n := len(cur); n > 0 && cur[n-1] == r {
				continue
			}
			cur = append(cur, r)
		default:
			flush()
		}
	}
	flush()
	return joinLetters(out)
}

// joinLetters joins every run of two or more one-letter words.
func joinLetters(ws []string) []string {
	out := make([]string, 0, len(ws))
	for i := 0; i < len(ws); {
		j := i
		for j < len(ws) && utf8.RuneCountInString(ws[j]) == 1 {
			j++
		}
		if j-i >= 2 {
			out = append(out, collapse(strings.Join(ws[i:j], "")))
			i = j
			continue
		}
		out = append(out, ws[i])
		i++
	}
	return out
}

// collapse reduces repeated letters to one.
func collapse(s string) string {
	var b strings.Builder
	var last rune = -1
	for _, r := range s {
		if r != last {
			b.WriteRune(r)
		}
		last = r
	}
	return b.String()
}

// Normalize returns the matching form of s: its normalized words separated
// by one space.
func Normalize(s string) string { return strings.Join(words(s), " ") }

// NormalizeTerm returns the stored form of a term the panel enters, or false
// when it is not a valid term: 2–64 characters, letters a–z and digits only
// after normalization.
func NormalizeTerm(s string) (string, bool) {
	t := Normalize(s)
	n := utf8.RuneCountInString(t)
	if n < TermMin || n > TermMax {
		return "", false
	}
	for _, r := range t {
		if r != ' ' && (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return "", false
		}
	}
	return t, true
}

// Matches returns the terms that occur in any of texts, in the order of
// terms.
func Matches(terms []Term, texts ...string) []Term {
	type text struct {
		words  []string
		joined string
	}
	ts := make([]text, 0, len(texts))
	for _, s := range texts {
		if strings.TrimSpace(s) == "" {
			continue
		}
		w := words(s)
		ts = append(ts, text{words: w, joined: strings.Join(w, "")})
	}
	var out []Term
	for _, term := range terms {
		tw := strings.Fields(term.Term)
		if len(tw) == 0 {
			continue
		}
		for _, t := range ts {
			if matches(term.Match, tw, t.words, t.joined) {
				out = append(out, term)
				break
			}
		}
	}
	return out
}

func matches(kind string, term, words []string, joined string) bool {
	switch kind {
	case MatchContains:
		return strings.Contains(joined, strings.Join(term, ""))
	case MatchWord:
		for i := 0; i+len(term) <= len(words); i++ {
			if slices.Equal(words[i:i+len(term)], term) {
				return true
			}
		}
	}
	return false
}

// Target is what a flag is about: a tayfa's name and description (Event
// zero) or an event's title and description.
type Target struct {
	Tayfa id.ID
	Event id.ID
}

// Check runs texts (the fields that were written) against the term list
// in the caller's transaction q and, when a term matches, opens the
// target's flag or adds the matched categories to its open flag. It never
// refuses the write; it fails only when the database does.
func Check(ctx context.Context, q *store.Queries, t Target, now time.Time, texts ...string) error {
	rows, err := q.ListModerationTerms(ctx)
	if err != nil {
		return fmt.Errorf("kelime listesi: %w", err)
	}
	if len(rows) == 0 {
		return nil
	}
	terms := make([]Term, len(rows))
	for i, r := range rows {
		terms[i] = Term{ID: id.ID(r.ID.Bytes), Term: r.Term, Match: r.Match, Category: r.Category}
	}
	matched := Matches(terms, texts...)
	if len(matched) == 0 {
		return nil
	}
	var cats []string
	for _, m := range matched {
		if !slices.Contains(cats, m.Category) {
			cats = append(cats, m.Category)
		}
	}
	slices.Sort(cats)
	ev := pgtype.UUID{}
	if t.Event != (id.ID{}) {
		ev = t.Event.PG()
	}
	if err := q.UpsertModerationFlag(ctx, store.UpsertModerationFlagParams{
		ID: id.New().PG(), TayfaID: t.Tayfa.PG(), EventID: ev, Categories: cats,
		Now: pgtype.Timestamptz{Time: now.UTC().Truncate(time.Microsecond), Valid: true},
	}); err != nil {
		return fmt.Errorf("kelime filtresi işareti: %w", err)
	}
	return nil
}
