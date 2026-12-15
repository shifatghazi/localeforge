package formats

import (
	"os"
	"strings"
	"testing"
)

func TestParseTSSample(t *testing.T) {
	data, err := os.ReadFile("../../samples/vehicle_ui_de.ts")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Parse("vehicle_ui_de.ts", data)
	if err != nil {
		t.Fatal(err)
	}
	if doc.SourceLang != "en-US" || doc.TargetLang != "de-DE" {
		t.Fatalf("langs = %q -> %q", doc.SourceLang, doc.TargetLang)
	}
	if len(doc.Units) != 14 {
		t.Fatalf("got %d units, want 14", len(doc.Units))
	}
	u := doc.Units[0]
	if u.Context != "ChargingScreen" || u.Source != "Charge Limit" || u.MaxLen != 16 || u.State != StateApproved {
		t.Fatalf("unexpected first unit: %+v", u)
	}
	if got := doc.Units[3]; got.State != StateNew || got.Target != "" {
		t.Fatalf("unfinished unit parsed as %+v", got)
	}
	var markup Unit
	for _, u := range doc.Units {
		if strings.HasPrefix(u.Source, "<b>") {
			markup = u
		}
	}
	if markup.Source != "<b>Update failed.</b> Try again later." {
		t.Fatalf("escaped markup not decoded: %q", markup.Source)
	}
}

func TestTSRoundTrip(t *testing.T) {
	in := &Document{SourceLang: "en-US", TargetLang: "fr-FR", Units: []Unit{
		{Context: "A", Key: "Hello", Source: "Hello", Comment: "maxlen=10", Target: "Bonjour", State: StateApproved, MaxLen: 10},
		{Context: "A", Key: "Open\x1fverb", Source: "Open", Comment: "verb", Target: "Ouvrir", State: StateDraft},
		{Context: "B", Key: "id.1", Source: "Bye", Target: ""},
	}}
	data, err := WriteTS(in)
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	for _, want := range []string{`language="fr_FR"`, `<translation>Bonjour</translation>`, `<translation type="unfinished">Ouvrir</translation>`, `<comment>verb</comment>`, `id="id.1"`} {
		if !strings.Contains(s, want) {
			t.Errorf("output missing %s:\n%s", want, s)
		}
	}
	out, err := ParseTS(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Units) != 3 {
		t.Fatalf("round trip lost units: %d", len(out.Units))
	}
	if out.Units[1].Key != "Open\x1fverb" || out.Units[2].Key != "id.1" {
		t.Fatalf("keys not preserved: %q %q", out.Units[1].Key, out.Units[2].Key)
	}
	if out.Units[0].State != StateApproved || out.Units[1].State != StateDraft || out.Units[2].State != StateNew {
		t.Fatalf("states not preserved: %+v", out.Units)
	}
}

func TestParseTSSkipsObsolete(t *testing.T) {
	doc, err := ParseTS([]byte(`<TS version="2.1"><context><name>X</name>
		<message><source>Old</source><translation type="vanished">Alt</translation></message>
		<message><source>New</source><translation>Neu</translation></message></context></TS>`))
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Units) != 1 || doc.Units[0].Source != "New" {
		t.Fatalf("got %+v", doc.Units)
	}
}

func TestXLIFFSampleAndRoundTrip(t *testing.T) {
	data, err := os.ReadFile("../../samples/release_notes_fr.xlf")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Parse("release_notes_fr.xlf", data)
	if err != nil {
		t.Fatal(err)
	}
	if doc.TargetLang != "fr-FR" || len(doc.Units) != 5 {
		t.Fatalf("got lang %q, %d units", doc.TargetLang, len(doc.Units))
	}
	if u := doc.Units[0]; u.Key != "rn.title" || u.MaxLen != 30 || u.State != StateApproved || u.Comment != "Release Notes headline" {
		t.Fatalf("first unit: %+v", u)
	}
	if doc.Units[2].State != StateNew {
		t.Fatalf("untranslated unit state = %s", doc.Units[2].State)
	}
	out, err := WriteXLIFF(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `xmlns="urn:oasis:names:tc:xliff:document:1.2"`) || !strings.Contains(string(out), `state="final"`) {
		t.Fatalf("bad xliff output:\n%s", out)
	}
	again, err := ParseXLIFF(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Units) != 5 || again.Units[0].Target != doc.Units[0].Target || again.Units[0].MaxLen != 30 {
		t.Fatalf("round trip mismatch: %+v", again.Units[0])
	}
}

func TestNormalizeLocale(t *testing.T) {
	for in, want := range map[string]string{"de_DE": "de-DE", "FR-fr": "fr-FR", "zh-Hans-CN": "zh-Hans-CN", "": ""} {
		if got := NormalizeLocale(in); got != want {
			t.Errorf("NormalizeLocale(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUnsupportedFormat(t *testing.T) {
	if _, err := Parse("strings.json", nil); err == nil {
		t.Fatal("expected error for .json")
	}
}
