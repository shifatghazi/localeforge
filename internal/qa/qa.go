// Package qa runs automated checks on a translation before it can ship in
// a firmware build. Errors block release; warnings go to a reviewer.
package qa

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Severity string

const (
	Error   Severity = "error"
	Warning Severity = "warning"
)

// Issue is one QA finding.
type Issue struct {
	Code     string   `json:"code"`
	Severity Severity `json:"severity"`
	Message  string   `json:"message"`
}

// Glossary holds terminology rules.
type Glossary struct {
	// DoNotTranslate terms must appear verbatim in every translation
	// (feature names, product names, units like "kWh").
	DoNotTranslate []string `json:"do_not_translate"`
	// Terms maps a source term to its approved translation per language
	// ("Charge Port" -> {"de": "Ladeanschluss"}).
	Terms map[string]map[string]string `json:"terms"`
}

// LoadGlossary reads a glossary JSON file. An empty path returns an empty glossary.
func LoadGlossary(path string) (Glossary, error) {
	var g Glossary
	if path == "" {
		return g, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return g, err
	}
	g, err = ParseGlossary(data)
	if err != nil {
		return g, fmt.Errorf("glossary %s: %w", path, err)
	}
	return g, nil
}

// ParseGlossary decodes glossary JSON.
func ParseGlossary(data []byte) (Glossary, error) {
	var g Glossary
	err := json.Unmarshal(data, &g)
	return g, err
}

// Hit is a glossary rule that applies to a given source string.
type Hit struct {
	Term     string `json:"term"`
	Expected string `json:"expected"` // required text in the translation
	Verbatim bool   `json:"verbatim"` // true for do-not-translate terms
}

// Hits returns the glossary rules that apply to source for a locale.
func (g Glossary) Hits(source, locale string) []Hit {
	var hits []Hit
	lower := strings.ToLower(source)
	for _, t := range g.DoNotTranslate {
		if containsTerm(lower, strings.ToLower(t)) {
			hits = append(hits, Hit{Term: t, Expected: t, Verbatim: true})
		}
	}
	lang := strings.ToLower(strings.SplitN(locale, "-", 2)[0])
	terms := make([]string, 0, len(g.Terms))
	for t := range g.Terms {
		terms = append(terms, t)
	}
	sort.Strings(terms)
	for _, t := range terms {
		tr := g.Terms[t]
		exp, ok := tr[locale]
		if !ok {
			exp, ok = tr[lang]
		}
		if ok && containsTerm(lower, strings.ToLower(t)) {
			hits = append(hits, Hit{Term: t, Expected: exp})
		}
	}
	return hits
}

// containsTerm matches whole words so "Mode" doesn't match "Model".
func containsTerm(haystack, term string) bool {
	for i := 0; ; {
		j := strings.Index(haystack[i:], term)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(term)
		before, _ := utf8.DecodeLastRuneInString(haystack[:start])
		after, _ := utf8.DecodeRuneInString(haystack[end:])
		if (start == 0 || !isWord(before)) && (end == len(haystack) || !isWord(after)) {
			return true
		}
		i = start + 1
	}
}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// Placeholders: Qt (%1, %L1, %n), printf (%s, %d, %.1f), and ICU/brace ({name}, {0}).
var (
	placeholderRe = regexp.MustCompile(`%L?\d+|%n|%[-+0#]*\d*(?:\.\d+)?[sdifuxXc@]|\{[A-Za-z0-9_]+\}`)
	tagRe         = regexp.MustCompile(`</?[A-Za-z][A-Za-z0-9]*\s*/?>`)
)

// Placeholders returns the placeholders in s, sorted, for multiset comparison.
func Placeholders(s string) []string {
	// "100%" followed by a space is a literal percent, not a placeholder.
	ps := placeholderRe.FindAllString(strings.ReplaceAll(s, "%%", ""), -1)
	sort.Strings(ps)
	return ps
}

func tags(s string) []string {
	ts := tagRe.FindAllString(s, -1)
	for i := range ts {
		ts[i] = strings.ReplaceAll(ts[i], " ", "")
	}
	sort.Strings(ts)
	return ts
}

// Input is everything the checker needs for one string.
type Input struct {
	Source   string
	Target   string
	Locale   string
	MaxLen   int
	Glossary Glossary
}

// Check runs every rule and returns the issues found (nil if clean).
func Check(in Input) []Issue {
	var issues []Issue
	add := func(code string, sev Severity, format string, args ...any) {
		issues = append(issues, Issue{Code: code, Severity: sev, Message: fmt.Sprintf(format, args...)})
	}

	if strings.TrimSpace(in.Target) == "" {
		add("empty", Error, "translation is empty")
		return issues
	}

	if a, b := Placeholders(in.Source), Placeholders(in.Target); !equal(a, b) {
		add("placeholder_mismatch", Error, "placeholders differ: source %v, translation %v", a, b)
	}
	if a, b := tags(in.Source), tags(in.Target); !equal(a, b) {
		add("tag_mismatch", Error, "markup tags differ: source %v, translation %v", a, b)
	}
	if in.MaxLen > 0 {
		if n := DisplayLen(in.Target); n > in.MaxLen {
			add("too_long", Error, "%d characters exceeds the UI limit of %d", n, in.MaxLen)
		}
	}
	for _, h := range in.Glossary.Hits(in.Source, in.Locale) {
		if h.Verbatim && !strings.Contains(in.Target, h.Expected) {
			add("do_not_translate", Error, "%q must stay untranslated", h.Term)
		} else if !h.Verbatim && !strings.Contains(strings.ToLower(in.Target), strings.ToLower(h.Expected)) {
			add("glossary", Warning, "%q should be translated as %q", h.Term, h.Expected)
		}
	}
	if lead(in.Source) != lead(in.Target) || trail(in.Source) != trail(in.Target) {
		add("whitespace", Warning, "leading/trailing whitespace differs from source")
	}
	if in.Target == in.Source && hasTranslatableText(in.Source, in.Glossary) {
		add("untranslated", Warning, "translation is identical to source")
	}
	return issues
}

// HasErrors reports whether any issue blocks release.
func HasErrors(issues []Issue) bool {
	for _, i := range issues {
		if i.Severity == Error {
			return true
		}
	}
	return false
}

// DisplayLen counts characters as the UI renders them, ignoring markup.
func DisplayLen(s string) int { return utf8.RuneCountInString(tagRe.ReplaceAllString(s, "")) }

func lead(s string) string  { return s[:len(s)-len(strings.TrimLeftFunc(s, unicode.IsSpace))] }
func trail(s string) string { return s[len(strings.TrimRightFunc(s, unicode.IsSpace)):] }

// hasTranslatableText is false for strings like "%1 kWh" or "Autopilot"
// that legitimately stay the same in every language.
func hasTranslatableText(s string, g Glossary) bool {
	s = placeholderRe.ReplaceAllString(s, "")
	s = tagRe.ReplaceAllString(s, "")
	for _, t := range g.DoNotTranslate {
		s = strings.ReplaceAll(s, t, "")
	}
	letters := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			letters++
		}
	}
	return letters > 3
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
