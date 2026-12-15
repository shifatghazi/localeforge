package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shifatghazi/localeforge/internal/qa"
	"github.com/shifatghazi/localeforge/internal/tm"
)

func TestBuildPromptIncludesGrounding(t *testing.T) {
	_, user := BuildPrompt(Request{
		Source: "Open Charge Port", Context: "ChargingScreen", Locale: "de-DE", MaxLen: 20,
		Placeholders:    []string{"%1"},
		Glossary:        []qa.Hit{{Term: "Charge Port", Expected: "Ladeanschluss"}, {Term: "Wi-Fi", Expected: "Wi-Fi", Verbatim: true}},
		Memory:          []tm.Match{{Source: "Close Charge Port", Target: "Ladeanschluss schließen", Score: 0.81}},
		PreviousAttempt: "Ladeanschlussklappe jetzt öffnen",
		Problems:        []qa.Issue{{Message: "32 characters exceeds the UI limit of 20"}},
	})
	for _, want := range []string{
		"de-DE", "ChargingScreen", "Character limit: 20", "%1",
		`"Charge Port" -> "Ladeanschluss"`, `"Wi-Fi": DO NOT TRANSLATE`,
		"Ladeanschluss schließen", "0.81", "exceeds the UI limit",
	} {
		if !strings.Contains(user, want) {
			t.Errorf("prompt missing %q:\n%s", want, user)
		}
	}
}

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		`"Ladelimit"`:             "Ladelimit",
		"```\nLadelimit\n```":     "Ladelimit",
		"  „Entfrosten“ ":         "Entfrosten",
		`Sagen Sie "Hallo" bitte`: `Sagen Sie "Hallo" bitte`,
	} {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestClientTranslate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer k" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		var body struct {
			Model    string        `json:"model"`
			Messages []chatMessage `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Model != "test-model" || len(body.Messages) != 2 {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"\"Entfrosten\""}}]}`))
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, APIKey: "k", Model: "test-model"}
	got, err := c.Translate(context.Background(), Request{Source: "Defrost", Locale: "de-DE"})
	if err != nil {
		t.Fatal(err)
	}
	if got != "Entfrosten" {
		t.Fatalf("got %q", got)
	}
}

func TestClientErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"rate limited"}`, http.StatusTooManyRequests)
	}))
	defer srv.Close()
	_, err := (&Client{BaseURL: srv.URL, Model: "m"}).Translate(context.Background(), Request{Source: "x"})
	if err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("expected 429 error, got %v", err)
	}
}

func TestPseudoTranslatorKeepsProtectedText(t *testing.T) {
	src := "<b>Connect</b> to Wi-Fi to install %1"
	out, _ := PseudoTranslator{}.Translate(context.Background(), Request{
		Source: src, Glossary: []qa.Hit{{Term: "Wi-Fi", Expected: "Wi-Fi", Verbatim: true}},
	})
	issues := qa.Check(qa.Input{Source: src, Target: out, Glossary: qa.Glossary{DoNotTranslate: []string{"Wi-Fi"}}})
	if qa.HasErrors(issues) {
		t.Fatalf("pseudo output %q failed QA: %+v", out, issues)
	}
	if !strings.HasPrefix(out, "[") || !strings.Contains(out, "Çöññéçt") {
		t.Fatalf("unexpected pseudo output %q", out)
	}
}

func TestPseudoTranslatorRespectsMaxLen(t *testing.T) {
	out, _ := PseudoTranslator{}.Translate(context.Background(), Request{Source: "Defrost", MaxLen: 9})
	if n := len([]rune(out)); n > 9 {
		t.Fatalf("%q is %d chars, limit 9", out, n)
	}
}
