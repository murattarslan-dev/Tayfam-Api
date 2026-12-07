package catalog

import "slices"

// InterestColor is a key of the interest palette (ADR-0025 "Notlar
// 2026-12-07"; platform owner, chat 2026-12-07 14:28). The tones of each
// key in the light and dark theme, and the text drawn on them, live in the
// client (Tayfam-App core/tema/tayfam_ilgi_renkleri.dart); the catalog only
// carries the key, never a hex value. An event's colour is its type's main
// interest's colour.
type InterestColor struct {
	Key string
	// Labels are the panel's names of the colour ("tr" and "en").
	Labels map[string]string
}

// ColorGeneral is the colour of the general interest and the client's
// fallback for a key it does not know.
const ColorGeneral = "lavanta"

// InterestColors returns the palette, in the order the panel offers it.
// The keys are the same as the CHECK of catalog_interests.color (00077)
// and the InterestColor enum of gateway.yaml; a new key needs all three
// and the client's palette.
func InterestColors() []InterestColor {
	return []InterestColor{
		{Key: "mango", Labels: map[string]string{"tr": "Mango", "en": "Mango"}},
		{Key: "orman", Labels: map[string]string{"tr": "Orman yeşili", "en": "Forest green"}},
		{Key: "deniz", Labels: map[string]string{"tr": "Deniz mavisi", "en": "Sea blue"}},
		{Key: "nar", Labels: map[string]string{"tr": "Nar", "en": "Pomegranate"}},
		{Key: "mor", Labels: map[string]string{"tr": "Mor", "en": "Purple"}},
		{Key: "turkuaz", Labels: map[string]string{"tr": "Turkuaz", "en": "Turquoise"}},
		{Key: "fistik", Labels: map[string]string{"tr": "Fıstık yeşili", "en": "Pistachio"}},
		{Key: "tarcin", Labels: map[string]string{"tr": "Tarçın", "en": "Cinnamon"}},
		{Key: "bordo", Labels: map[string]string{"tr": "Bordo", "en": "Burgundy"}},
		{Key: "fusya", Labels: map[string]string{"tr": "Fuşya", "en": "Fuchsia"}},
		{Key: "limon", Labels: map[string]string{"tr": "Limon", "en": "Lemon"}},
		{Key: "mandalina", Labels: map[string]string{"tr": "Mandalina", "en": "Tangerine"}},
		{Key: "civit", Labels: map[string]string{"tr": "Çivit", "en": "Indigo"}},
		{Key: "petrol", Labels: map[string]string{"tr": "Petrol mavisi", "en": "Petrol blue"}},
		{Key: ColorGeneral, Labels: map[string]string{"tr": "Lavanta gri", "en": "Lavender grey"}},
	}
}

// ValidColor reports whether key is a key of the interest palette.
func ValidColor(key string) bool {
	return slices.ContainsFunc(InterestColors(), func(c InterestColor) bool { return c.Key == key })
}
