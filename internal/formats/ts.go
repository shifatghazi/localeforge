package formats

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strings"
)

// Qt Linguist .ts structures (see https://doc.qt.io/qt-6/linguist-ts-file-format.html).
type tsFile struct {
	XMLName        xml.Name    `xml:"TS"`
	Version        string      `xml:"version,attr"`
	Language       string      `xml:"language,attr,omitempty"`
	SourceLanguage string      `xml:"sourcelanguage,attr,omitempty"`
	Contexts       []tsContext `xml:"context"`
}

type tsContext struct {
	Name     string      `xml:"name"`
	Messages []tsMessage `xml:"message"`
}

type tsLocation struct {
	Filename string `xml:"filename,attr,omitempty"`
	Line     string `xml:"line,attr,omitempty"`
}

type tsMessage struct {
	ID           string        `xml:"id,attr,omitempty"`
	Locations    []tsLocation  `xml:"location"`
	Source       string        `xml:"source"`
	Comment      string        `xml:"comment,omitempty"`
	ExtraComment string        `xml:"extracomment,omitempty"`
	Translation  tsTranslation `xml:"translation"`
}

type tsTranslation struct {
	Type string `xml:"type,attr,omitempty"` // "unfinished", "vanished", "obsolete" or empty (finished)
	Text string `xml:",chardata"`
}

// ParseTS decodes a Qt Linguist .ts file.
func ParseTS(data []byte) (*Document, error) {
	var f tsFile
	if err := xml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("parse .ts: %w", err)
	}
	doc := &Document{
		Format:     "ts",
		SourceLang: NormalizeLocale(f.SourceLanguage),
		TargetLang: NormalizeLocale(f.Language),
	}
	for _, c := range f.Contexts {
		for _, m := range c.Messages {
			t := m.Translation
			if t.Type == "vanished" || t.Type == "obsolete" {
				continue // removed from the UI; never ship
			}
			comment := strings.TrimSpace(strings.Join(nonEmpty(m.Comment, m.ExtraComment), " | "))
			key := m.ID
			if key == "" {
				// Qt identifies a message by context + source + disambiguation comment.
				key = m.Source
				if m.Comment != "" {
					key += "\x1f" + m.Comment
				}
			}
			u := Unit{
				Context: c.Name,
				Key:     key,
				Source:  m.Source,
				Comment: comment,
				MaxLen:  maxLenFromComment(comment),
				Target:  t.Text,
			}
			switch {
			case t.Text == "":
				u.State = StateNew
			case t.Type == "unfinished":
				u.State = StateDraft
			default:
				u.State = StateApproved
			}
			doc.Units = append(doc.Units, u)
		}
	}
	return doc, nil
}

// WriteTS encodes doc as a Qt Linguist .ts file. Only approved translations
// are written as finished; everything else is marked unfinished so lrelease
// falls back to the source text instead of shipping an unreviewed string.
func WriteTS(doc *Document) ([]byte, error) {
	f := tsFile{
		Version:        "2.1",
		Language:       qtLocale(doc.TargetLang),
		SourceLanguage: qtLocale(doc.SourceLang),
	}
	index := map[string]int{}
	for _, u := range doc.Units {
		i, ok := index[u.Context]
		if !ok {
			i = len(f.Contexts)
			index[u.Context] = i
			f.Contexts = append(f.Contexts, tsContext{Name: u.Context})
		}
		m := tsMessage{Source: u.Source}
		if src, comment, found := strings.Cut(u.Key, "\x1f"); found && src == u.Source {
			m.Comment = comment
		} else if u.Key != u.Source && !found {
			m.ID = u.Key
		}
		if u.Comment != "" && m.Comment == "" {
			m.ExtraComment = u.Comment
		}
		m.Translation.Text = u.Target
		if u.State != StateApproved || u.Target == "" {
			m.Translation.Type = "unfinished"
		}
		f.Contexts[i].Messages = append(f.Contexts[i].Messages, m)
	}
	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	buf.WriteString("<!DOCTYPE TS>\n")
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "    ")
	if err := enc.Encode(f); err != nil {
		return nil, err
	}
	buf.WriteString("\n")
	return buf.Bytes(), nil
}

func nonEmpty(ss ...string) []string {
	var out []string
	for _, s := range ss {
		if strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}
