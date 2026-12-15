package formats

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strconv"
)

// XLIFF 1.2 structures (http://docs.oasis-open.org/xliff/v1.2/os/xliff-core.html).
type xliffFile struct {
	XMLName xml.Name    `xml:"xliff"`
	Xmlns   string      `xml:"xmlns,attr,omitempty"`
	Version string      `xml:"version,attr"`
	Files   []xliffBody `xml:"file"`
}

type xliffBody struct {
	Original       string           `xml:"original,attr"`
	SourceLanguage string           `xml:"source-language,attr"`
	TargetLanguage string           `xml:"target-language,attr,omitempty"`
	Datatype       string           `xml:"datatype,attr"`
	Units          []xliffTransUnit `xml:"body>trans-unit"`
}

type xliffTransUnit struct {
	ID       string       `xml:"id,attr"`
	MaxWidth string       `xml:"maxwidth,attr,omitempty"`
	SizeUnit string       `xml:"size-unit,attr,omitempty"`
	Source   string       `xml:"source"`
	Target   *xliffTarget `xml:"target,omitempty"`
	Notes    []string     `xml:"note"`
}

type xliffTarget struct {
	State string `xml:"state,attr,omitempty"`
	Text  string `xml:",chardata"`
}

// ParseXLIFF decodes an XLIFF 1.2 document.
func ParseXLIFF(data []byte) (*Document, error) {
	var x xliffFile
	if err := xml.Unmarshal(data, &x); err != nil {
		return nil, fmt.Errorf("parse xliff: %w", err)
	}
	doc := &Document{Format: "xliff"}
	for _, f := range x.Files {
		if doc.SourceLang == "" {
			doc.SourceLang = NormalizeLocale(f.SourceLanguage)
		}
		if doc.TargetLang == "" {
			doc.TargetLang = NormalizeLocale(f.TargetLanguage)
		}
		for _, tu := range f.Units {
			u := Unit{
				Context: f.Original,
				Key:     tu.ID,
				Source:  tu.Source,
				Comment: joinNotes(tu.Notes),
				State:   StateNew,
			}
			if n, err := strconv.Atoi(tu.MaxWidth); err == nil && (tu.SizeUnit == "" || tu.SizeUnit == "char") {
				u.MaxLen = n
			} else {
				u.MaxLen = maxLenFromComment(u.Comment)
			}
			if tu.Target != nil && tu.Target.Text != "" {
				u.Target = tu.Target.Text
				switch tu.Target.State {
				case "final", "signed-off":
					u.State = StateApproved
				default:
					u.State = StateDraft
				}
			}
			doc.Units = append(doc.Units, u)
		}
	}
	return doc, nil
}

// WriteXLIFF encodes doc as XLIFF 1.2, one <file> per context.
func WriteXLIFF(doc *Document) ([]byte, error) {
	x := xliffFile{Xmlns: "urn:oasis:names:tc:xliff:document:1.2", Version: "1.2"}
	index := map[string]int{}
	for _, u := range doc.Units {
		i, ok := index[u.Context]
		if !ok {
			i = len(x.Files)
			index[u.Context] = i
			x.Files = append(x.Files, xliffBody{
				Original:       u.Context,
				SourceLanguage: doc.SourceLang,
				TargetLanguage: doc.TargetLang,
				Datatype:       "plaintext",
			})
		}
		tu := xliffTransUnit{ID: u.Key, Source: u.Source}
		if u.MaxLen > 0 {
			tu.MaxWidth = strconv.Itoa(u.MaxLen)
			tu.SizeUnit = "char"
		}
		if u.Comment != "" {
			tu.Notes = []string{u.Comment}
		}
		if u.Target != "" {
			state := "translated"
			if u.State == StateApproved {
				state = "final"
			}
			tu.Target = &xliffTarget{State: state, Text: u.Target}
		}
		x.Files[i].Units = append(x.Files[i].Units, tu)
	}
	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	if err := enc.Encode(x); err != nil {
		return nil, err
	}
	buf.WriteString("\n")
	return buf.Bytes(), nil
}

func joinNotes(notes []string) string {
	out := ""
	for _, n := range nonEmpty(notes...) {
		if out != "" {
			out += " | "
		}
		out += n
	}
	return out
}
