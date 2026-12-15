// Package llm builds translation prompts grounded in glossary rules and
// translation-memory matches (RAG), and calls a chat-completion model.
package llm

import (
	"context"
	"fmt"
	"strings"

	"github.com/shifatghazi/localeforge/internal/qa"
	"github.com/shifatghazi/localeforge/internal/tm"
)

// Request is everything the model needs to translate one UI string.
type Request struct {
	Source       string
	Context      string // screen or file the string lives in
	Comment      string // developer note
	Locale       string // target, e.g. "de-DE"
	MaxLen       int
	Glossary     []qa.Hit
	Memory       []tm.Match // similar approved translations
	Placeholders []string
	// PreviousAttempt and Problems are set on a retry after QA failed.
	PreviousAttempt string
	Problems        []qa.Issue
}

// Translator produces a translation for a request.
type Translator interface {
	Translate(ctx context.Context, r Request) (string, error)
	Name() string
}

const systemPrompt = `You are a professional software localizer for an electric vehicle's touchscreen UI and over-the-air release notes.
Rules:
- Return ONLY the translated string. No quotes, no explanations, no markdown.
- Keep every placeholder exactly as written (%1, %L1, %n, %s, {name}) and every markup tag (<b>, </b>, <br/>).
- Never translate terms marked DO NOT TRANSLATE. Use the required glossary translations.
- Respect the character limit; drivers read this at a glance, so prefer short, clear wording.
- Match the tone and terminology of the reference translations.`

// BuildPrompt returns the system and user messages for a request.
func BuildPrompt(r Request) (system, user string) {
	var b strings.Builder
	fmt.Fprintf(&b, "Translate from English to %s.\n\n", r.Locale)
	fmt.Fprintf(&b, "String: %s\n", r.Source)
	if r.Context != "" {
		fmt.Fprintf(&b, "Screen/context: %s\n", r.Context)
	}
	if r.Comment != "" {
		fmt.Fprintf(&b, "Developer note: %s\n", r.Comment)
	}
	if r.MaxLen > 0 {
		fmt.Fprintf(&b, "Character limit: %d (currently %d in English)\n", r.MaxLen, qa.DisplayLen(r.Source))
	}
	if len(r.Placeholders) > 0 {
		fmt.Fprintf(&b, "Placeholders to keep: %s\n", strings.Join(r.Placeholders, " "))
	}
	if len(r.Glossary) > 0 {
		b.WriteString("\nTerminology:\n")
		for _, h := range r.Glossary {
			if h.Verbatim {
				fmt.Fprintf(&b, "- %q: DO NOT TRANSLATE\n", h.Term)
			} else {
				fmt.Fprintf(&b, "- %q -> %q\n", h.Term, h.Expected)
			}
		}
	}
	if len(r.Memory) > 0 {
		b.WriteString("\nReference translations (approved):\n")
		for _, m := range r.Memory {
			fmt.Fprintf(&b, "- %q -> %q (similarity %.2f)\n", m.Source, m.Target, m.Score)
		}
	}
	if r.PreviousAttempt != "" {
		fmt.Fprintf(&b, "\nYour previous answer %q failed automated checks:\n", r.PreviousAttempt)
		for _, p := range r.Problems {
			fmt.Fprintf(&b, "- %s\n", p.Message)
		}
		b.WriteString("Fix these problems.\n")
	}
	return systemPrompt, b.String()
}

// Clean strips wrapping a model sometimes adds despite instructions.
func Clean(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		s = strings.TrimPrefix(s, "```")
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
		s = strings.TrimSuffix(strings.TrimSpace(s), "```")
		s = strings.TrimSpace(s)
	}
	for _, q := range [][2]string{{`"`, `"`}, {"“", "”"}, {"„", "“"}, {"«", "»"}, {"'", "'"}} {
		if len(s) >= len(q[0])+len(q[1]) && strings.HasPrefix(s, q[0]) && strings.HasSuffix(s, q[1]) {
			s = strings.TrimSuffix(strings.TrimPrefix(s, q[0]), q[1])
			break
		}
	}
	return s
}
