// Package formats reads and writes the localization file formats used in
// firmware builds: Qt Linguist (.ts) and XLIFF 1.2 (.xlf/.xliff).
package formats

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// State is the normalized translation state shared by every format.
type State string

const (
	StateNew      State = "new"      // no translation yet
	StateDraft    State = "draft"    // translated, not yet reviewed
	StateApproved State = "approved" // reviewed and ready to ship
)

// Unit is one translatable string, independent of file format.
type Unit struct {
	Context string // Qt context / XLIFF file "original" (e.g. ChargingScreen)
	Key     string // stable identity inside the context
	Source  string // source-language text
	Comment string // note for translators
	MaxLen  int    // UI length budget in characters; 0 = unlimited
	Target  string // translation (may be empty)
	State   State
}

// Document is a parsed localization file.
type Document struct {
	Format     string // "ts" or "xliff"
	SourceLang string
	TargetLang string
	Units      []Unit
}

// Format identifies a file format from its name.
func Format(filename string) (string, error) {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".ts":
		return "ts", nil
	case ".xlf", ".xliff":
		return "xliff", nil
	}
	return "", fmt.Errorf("unsupported file type %q (want .ts, .xlf or .xliff)", filename)
}

// Parse decodes data according to the file name's extension.
func Parse(filename string, data []byte) (*Document, error) {
	f, err := Format(filename)
	if err != nil {
		return nil, err
	}
	if f == "ts" {
		return ParseTS(data)
	}
	return ParseXLIFF(data)
}

// Write encodes doc in the requested format ("ts" or "xliff").
func Write(format string, doc *Document) ([]byte, error) {
	switch format {
	case "ts":
		return WriteTS(doc)
	case "xliff":
		return WriteXLIFF(doc)
	}
	return nil, fmt.Errorf("unsupported export format %q", format)
}

var maxLenRe = regexp.MustCompile(`(?i)\bmaxlen\s*[=:]\s*(\d+)`)

// maxLenFromComment extracts a "maxlen=24" hint that UI developers put in
// translator comments, since Qt .ts has no native length attribute.
func maxLenFromComment(s string) int {
	m := maxLenRe.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// NormalizeLocale turns "de_DE" / "de-de" into "de-DE".
func NormalizeLocale(l string) string {
	l = strings.ReplaceAll(strings.TrimSpace(l), "_", "-")
	parts := strings.Split(l, "-")
	if len(parts) == 0 || parts[0] == "" {
		return ""
	}
	parts[0] = strings.ToLower(parts[0])
	for i := 1; i < len(parts); i++ {
		if len(parts[i]) == 2 {
			parts[i] = strings.ToUpper(parts[i])
		}
	}
	return strings.Join(parts, "-")
}

// qtLocale turns "de-DE" into "de_DE" for .ts headers.
func qtLocale(l string) string { return strings.ReplaceAll(l, "-", "_") }
