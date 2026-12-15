package qa

import (
	"testing"
)

var glossary = Glossary{
	DoNotTranslate: []string{"Wi-Fi", "kW"},
	Terms:          map[string]map[string]string{"Charge Port": {"de": "Ladeanschluss"}},
}

func codes(issues []Issue) map[string]bool {
	m := map[string]bool{}
	for _, i := range issues {
		m[i.Code] = true
	}
	return m
}

func TestCheck(t *testing.T) {
	tests := []struct {
		name   string
		in     Input
		want   []string
		clean  bool
		errors bool
	}{
		{name: "clean", in: Input{Source: "Charge limit set to %1%", Target: "Ladelimit auf %1% gesetzt", Locale: "de-DE", MaxLen: 32}, clean: true},
		{name: "empty", in: Input{Source: "Defrost", Target: "  "}, want: []string{"empty"}, errors: true},
		{name: "missing placeholder", in: Input{Source: "Time to full: %1 h %2 min", Target: "Voll in %1 Std"}, want: []string{"placeholder_mismatch"}, errors: true},
		{name: "reordered placeholders ok", in: Input{Source: "%1 of %2", Target: "%2 中的 %1"}, clean: true},
		{name: "brace placeholder", in: Input{Source: "Open {app_name}", Target: "Ouvrir {appname}"}, want: []string{"placeholder_mismatch"}, errors: true},
		{name: "literal percent is not a placeholder", in: Input{Source: "Battery at 80% done", Target: "Batterie bei 80% fertig"}, clean: true},
		{name: "tag mismatch", in: Input{Source: "<b>Update failed.</b> Try again.", Target: "<b>Update fehlgeschlagen. Erneut versuchen."}, want: []string{"tag_mismatch"}, errors: true},
		{name: "too long", in: Input{Source: "Open Charge Port", Target: "Ladeanschlussklappe jetzt öffnen", Locale: "de-DE", MaxLen: 20}, want: []string{"too_long"}, errors: true},
		{name: "umlauts count as one character", in: Input{Source: "Open Charge Port", Target: "Ladeanschluss öffnen", Locale: "de-DE", MaxLen: 20}, clean: true},
		{name: "do not translate", in: Input{Source: "Connect to Wi-Fi", Target: "Mit WLAN verbinden", Locale: "de-DE", Glossary: glossary}, want: []string{"do_not_translate"}, errors: true},
		{name: "glossary term", in: Input{Source: "Open Charge Port", Target: "Ladeklappe öffnen", Locale: "de-DE", Glossary: glossary}, want: []string{"glossary"}},
		{name: "glossary falls back to language", in: Input{Source: "Open Charge Port", Target: "Ladeanschluss öffnen", Locale: "de-AT", Glossary: glossary}, clean: true},
		{name: "whole-word glossary match", in: Input{Source: "Charging at 7 kWh", Target: "Laden mit 7 kWh", Locale: "de-DE", Glossary: Glossary{DoNotTranslate: []string{"kW"}}}, clean: true},
		{name: "whitespace", in: Input{Source: "Range: ", Target: "Reichweite:"}, want: []string{"whitespace"}},
		{name: "untranslated", in: Input{Source: "Keep Climate On", Target: "Keep Climate On"}, want: []string{"untranslated"}},
		{name: "units only may match source", in: Input{Source: "%1 kW", Target: "%1 kW", Glossary: glossary}, clean: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			issues := Check(tc.in)
			if tc.clean && len(issues) != 0 {
				t.Fatalf("expected clean, got %+v", issues)
			}
			got := codes(issues)
			for _, c := range tc.want {
				if !got[c] {
					t.Errorf("missing issue %q in %+v", c, issues)
				}
			}
			if HasErrors(issues) != tc.errors {
				t.Errorf("HasErrors = %v, want %v (%+v)", HasErrors(issues), tc.errors, issues)
			}
		})
	}
}

func TestPlaceholders(t *testing.T) {
	got := Placeholders("%L1 of %2, %s left, %.1f kWh, {name}, 100%% sure")
	want := []string{"%.1f", "%2", "%L1", "%s", "{name}"}
	if !equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestLoadGlossary(t *testing.T) {
	g, err := LoadGlossary("../../samples/glossary.json")
	if err != nil {
		t.Fatal(err)
	}
	hits := g.Hits("Open Charge Port over Wi-Fi", "de-DE")
	if len(hits) != 2 {
		t.Fatalf("got hits %+v", hits)
	}
}
