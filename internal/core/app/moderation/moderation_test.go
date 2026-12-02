package moderation_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/murattarslan-dev/tayfam-api/internal/core/app/moderation"
)

// The term list is not in the repo (ADR-0012); these tests use harmless
// words only.

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{
		"Portakal":              "portakal",
		"PORTAKAL":              "portakal",
		"İSTANBUL Iğdır":        "istanbul igdir",
		"Şeker, çiçek; ÖĞÜT":    "seker cicek ogut",
		"p0rt4k4l":              "portakal",
		"p@rtakal":              "partakal",
		"5eker":                 "seker",
		"pooortakaaal":          "portakal",
		"p o r t a k a l":       "portakal",
		"p.o.r.t.a.k.a.l":       "portakal",
		"port\u200bakal":        "portakal",
		"porta\u00adkal":        "portakal",
		"se\u0301ker":           "seker",
		"\u0440ortakal":         "portakal", // Cyrillic er
		"  çok   boşluk  ":      "cok bosluk",
		"elma-armut":            "elma armut",
		"":                      "",
		"!!!":                   "",
		"2026 yaz kampı":        "2o26 yaz kampi", // 0→o: digits are letters too
		"a b elma":              "ab elma",
		"tek a harf":            "tek a harf",
		"ﬁ ligature stays word": "ﬁ ligature stays word",
	} {
		if got := moderation.Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, %q bekleniyordu", in, got, want)
		}
	}
}

func TestNormalizeTerm(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"Portakal", "portakal"},
		{" Kırmızı ELMA ", "kirmizi elma"},
		{"y4z", "yaz"},
	} {
		if got, ok := moderation.NormalizeTerm(c.in); !ok || got != c.want {
			t.Errorf("NormalizeTerm(%q) = %q %v, %q bekleniyordu", c.in, got, ok, c.want)
		}
	}
	for _, in := range []string{"", "a", "x", "!!", "ж", "日本", strings.Repeat("ab", 33)} {
		if got, ok := moderation.NormalizeTerm(in); ok {
			t.Errorf("NormalizeTerm(%q) = %q kabul edildi", in, got)
		}
	}
}

func TestMatches(t *testing.T) {
	terms := []moderation.Term{
		{Term: "portakal", Match: moderation.MatchWord, Category: moderation.CategoryOther},
		{Term: "kirmizi elma", Match: moderation.MatchWord, Category: moderation.CategoryGambling},
		{Term: "seker", Match: moderation.MatchContains, Category: moderation.CategoryDrugs},
	}
	keys := func(ts []moderation.Term) []string {
		var out []string
		for _, t := range ts {
			out = append(out, t.Term)
		}
		return out
	}
	for _, c := range []struct {
		texts []string
		want  []string
	}{
		{[]string{"Cumartesi portakal toplama"}, []string{"portakal"}},
		{[]string{"P0RT4K4L günü"}, []string{"portakal"}},
		{[]string{"p o r t a k a l"}, []string{"portakal"}},
		// A whole-word term does not match inside a longer word.
		{[]string{"portakalcı Ali"}, nil},
		{[]string{"Kırmızı elma bahçesi"}, []string{"kirmizi elma"}},
		{[]string{"kırmızı ve elma"}, nil},
		// A contains term matches inside a word and across spacing.
		{[]string{"Şekerleme atölyesi"}, []string{"seker"}},
		{[]string{"s.e.k.e.r"}, []string{"seker"}},
		{[]string{"tatlı", "Şekerci"}, []string{"seker"}},
		{[]string{"portakal ve şeker", "kırmızı elma"}, []string{"portakal", "kirmizi elma", "seker"}},
		{[]string{"", "  "}, nil},
		{nil, nil},
	} {
		if got := keys(moderation.Matches(terms, c.texts...)); !slices.Equal(got, c.want) {
			t.Errorf("Matches(%q) = %q, %q bekleniyordu", c.texts, got, c.want)
		}
	}
}

func TestValid(t *testing.T) {
	for _, m := range []string{moderation.MatchWord, moderation.MatchContains} {
		if !moderation.ValidMatch(m) {
			t.Errorf("%s geçersiz sayıldı", m)
		}
	}
	if moderation.ValidMatch("regex") {
		t.Error("regex geçerli sayıldı")
	}
	for _, c := range moderation.Categories {
		if !moderation.ValidCategory(c) {
			t.Errorf("%s geçersiz sayıldı", c)
		}
	}
	if moderation.ValidCategory("x") {
		t.Error("x geçerli sayıldı")
	}
}
