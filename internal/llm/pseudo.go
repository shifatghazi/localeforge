package llm

import (
	"context"
	"regexp"
	"strings"
)

// PseudoTranslator needs no API key. It pseudo-localizes text (accented
// letters, ~30% longer, bracketed) while keeping placeholders, tags and
// do-not-translate terms. It is the default for local runs and is useful
// on its own: pseudo-locales expose hard-coded strings and UI overflow
// before real translations exist.
type PseudoTranslator struct{}

func (PseudoTranslator) Name() string { return "pseudo" }

var protectedRe = regexp.MustCompile(`%L?\d+|%n|%[-+0#]*\d*(?:\.\d+)?[sdifuxXc@]|\{[A-Za-z0-9_]+\}|</?[A-Za-z][A-Za-z0-9]*\s*/?>`)

var accents = map[rune]rune{
	'a': 'á', 'e': 'é', 'i': 'í', 'o': 'ö', 'u': 'ü', 'c': 'ç', 'n': 'ñ', 'y': 'ý',
	'A': 'Å', 'E': 'É', 'I': 'Î', 'O': 'Ø', 'U': 'Û', 'C': 'Ç', 'N': 'Ñ', 'Y': 'Ý',
}

func (PseudoTranslator) Translate(_ context.Context, r Request) (string, error) {
	keep := map[string]bool{}
	for _, h := range r.Glossary {
		if h.Verbatim {
			keep[h.Term] = true
		}
	}
	// Protect DNT terms by swapping them for tokens first.
	text := r.Source
	var saved []string
	for term := range keep {
		if strings.Contains(text, term) {
			saved = append(saved, term)
			text = strings.ReplaceAll(text, term, "\x00"+string(rune('A'+len(saved)-1))+"\x00")
		}
	}
	var b strings.Builder
	last := 0
	for _, loc := range protectedRe.FindAllStringIndex(text, -1) {
		b.WriteString(accent(text[last:loc[0]]))
		b.WriteString(text[loc[0]:loc[1]])
		last = loc[1]
	}
	b.WriteString(accent(text[last:]))
	out := b.String()
	for i, term := range saved {
		out = strings.ReplaceAll(out, "\x00"+string(rune('A'+i))+"\x00", term)
	}
	// Expand ~30% unless that would break the length budget.
	pad := len([]rune(r.Source)) * 3 / 10
	if r.MaxLen > 0 {
		room := r.MaxLen - len([]rune(out)) - 2
		if pad > room {
			pad = room
		}
	}
	if pad < 0 {
		pad = 0
	}
	if r.MaxLen > 0 && len([]rune(out))+2 > r.MaxLen {
		return out, nil
	}
	return "[" + out + strings.Repeat("~", pad) + "]", nil
}

func accent(s string) string {
	inToken := false
	return strings.Map(func(r rune) rune {
		if r == 0 {
			inToken = !inToken
			return r
		}
		if inToken {
			return r
		}
		if a, ok := accents[r]; ok {
			return a
		}
		return r
	}, s)
}
