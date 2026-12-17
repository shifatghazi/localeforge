package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/shifatghazi/localeforge/internal/llm"
	"github.com/shifatghazi/localeforge/internal/qa"
	"github.com/shifatghazi/localeforge/internal/service"
	"github.com/shifatghazi/localeforge/internal/store"
	"github.com/shifatghazi/localeforge/internal/tm"
)

func newTestServer(t *testing.T) http.Handler {
	t.Helper()
	return newTestServerWith(t, Options{})
}

func newTestServerWith(t *testing.T, opts Options) http.Handler {
	t.Helper()
	gin.SetMode(gin.TestMode)
	g, err := qa.LoadGlossary("../../samples/glossary.json")
	if err != nil {
		t.Fatal(err)
	}
	svc := &service.Service{
		Store: store.NewMemoryStore(), Memory: &tm.MemoryIndex{}, Embedder: tm.HashEmbedder{},
		Translator: llm.PseudoTranslator{}, Glossary: g, SourceLang: "en-US",
	}
	return New(svc, nil, opts)
}

func do(t *testing.T, h http.Handler, method, url string, body []byte, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, url, bytes.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func upload(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", path[strings.LastIndex(path, "/")+1:])
	_, _ = fw.Write(data)
	_ = mw.Close()
	return do(t, h, http.MethodPost, "/api/projects/ui/import", buf.Bytes(), mw.FormDataContentType())
}

func TestEndToEnd(t *testing.T) {
	h := newTestServer(t)

	if w := upload(t, h, "../../samples/vehicle_ui_de.ts"); w.Code != http.StatusOK {
		t.Fatalf("import: %d %s", w.Code, w.Body)
	}

	// DataTables request for untranslated strings.
	w := do(t, h, http.MethodGet, "/api/projects/ui/strings?draw=3&start=0&length=5&locale=de-DE&status=missing&order[0][column]=0&order[0][dir]=asc", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("strings: %d %s", w.Code, w.Body)
	}
	var dt struct {
		Draw            int         `json:"draw"`
		RecordsTotal    int         `json:"recordsTotal"`
		RecordsFiltered int         `json:"recordsFiltered"`
		Data            []store.Row `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &dt); err != nil {
		t.Fatal(err)
	}
	if dt.Draw != 3 || dt.RecordsTotal != 14 || dt.RecordsFiltered != 9 || len(dt.Data) != 5 {
		t.Fatalf("unexpected DataTables payload: draw=%d total=%d filtered=%d rows=%d", dt.Draw, dt.RecordsTotal, dt.RecordsFiltered, len(dt.Data))
	}
	id := dt.Data[0].ID

	w = do(t, h, http.MethodPost, "/api/projects/ui/strings/"+itoa(id)+"/suggest?locale=de-DE", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("suggest: %d %s", w.Code, w.Body)
	}

	// Approving a string that breaks a placeholder is rejected with the QA issues.
	w = do(t, h, http.MethodPut, "/api/projects/ui/strings/"+itoa(id)+"/translations/de-DE",
		[]byte(`{"text":"Voll in Stunden","status":"approved"}`), "application/json")
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "placeholder_mismatch") {
		t.Fatalf("expected 422 with QA issues, got %d %s", w.Code, w.Body)
	}

	w = do(t, h, http.MethodPut, "/api/projects/ui/strings/"+itoa(id)+"/translations/de-DE",
		[]byte(`{"text":"Voll in: %1 Std. %2 Min.","status":"approved"}`), "application/json")
	if w.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}

	w = do(t, h, http.MethodGet, "/api/projects/ui/export?locale=de-DE&format=xliff", nil, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Voll in: %1 Std. %2 Min.") {
		t.Fatalf("export: %d %s", w.Code, w.Body)
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, "ui_de_DE.xlf") {
		t.Fatalf("Content-Disposition = %q", cd)
	}

	w = do(t, h, http.MethodGet, "/api/projects/ui/report", nil, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"approved":6`) {
		t.Fatalf("report: %d %s", w.Code, w.Body)
	}
}

func TestBadRequests(t *testing.T) {
	h := newTestServer(t)
	cases := []struct {
		method, url string
		body        string
		want        int
	}{
		{http.MethodPost, "/api/projects/ui/strings/abc/suggest?locale=de-DE", "", http.StatusBadRequest},
		{http.MethodPost, "/api/projects/ui/strings/999/suggest?locale=de-DE", "", http.StatusNotFound},
		{http.MethodGet, "/api/projects/ui/export?locale=de-DE&format=json", "", http.StatusBadRequest},
		{http.MethodPost, "/api/projects/ui/pretranslate", "", http.StatusBadRequest},
		{http.MethodPut, "/api/projects/ui/strings/1/translations/de-DE", `{"text":"x"}`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		w := do(t, h, tc.method, tc.url, []byte(tc.body), "application/json")
		if w.Code != tc.want {
			t.Errorf("%s %s = %d, want %d (%s)", tc.method, tc.url, w.Code, tc.want, w.Body)
		}
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestAdminPasswordProtectsWrites(t *testing.T) {
	h := newTestServerWith(t, Options{AdminPassword: "s3cret"})

	if w := do(t, h, http.MethodGet, "/api/projects/ui/report", nil, ""); w.Code != http.StatusOK {
		t.Fatalf("reads must stay public, got %d", w.Code)
	}
	w := do(t, h, http.MethodPost, "/api/projects/ui/pretranslate?locale=de-DE", nil, "")
	if w.Code != http.StatusUnauthorized || w.Header().Get("WWW-Authenticate") == "" {
		t.Fatalf("write without credentials: %d %v", w.Code, w.Header())
	}

	req := httptest.NewRequest(http.MethodPost, "/api/projects/ui/pretranslate?locale=de-DE", nil)
	req.SetBasicAuth("admin", "wrong")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/projects/ui/pretranslate?locale=de-DE", nil)
	req.SetBasicAuth("admin", "s3cret")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("correct password: %d %s", rec.Code, rec.Body)
	}

	w = do(t, h, http.MethodGet, "/api/config", nil, "")
	if !strings.Contains(w.Body.String(), `"read_only_public":true`) {
		t.Fatalf("config: %s", w.Body)
	}
}

func TestSandboxOpensOnlyVisitorProjects(t *testing.T) {
	h := newTestServerWith(t, Options{AdminPassword: "s3cret", Sandbox: true})

	w := do(t, h, http.MethodPost, "/api/sandbox", nil, "")
	if w.Code != http.StatusCreated {
		t.Fatalf("create sandbox: %d %s", w.Code, w.Body)
	}
	var created struct{ Project string }
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || !service.IsSandboxProject(created.Project) {
		t.Fatalf("bad sandbox response %s (%v)", w.Body, err)
	}
	base := "/api/projects/" + created.Project

	// Suggest, review and pre-translate work without credentials in the sandbox.
	if w := do(t, h, http.MethodPost, base+"/pretranslate?locale=de-DE", nil, ""); w.Code != http.StatusOK {
		t.Fatalf("sandbox pretranslate: %d %s", w.Code, w.Body)
	}
	if w := do(t, h, http.MethodPost, base+"/strings/1/suggest?locale=de-DE", nil, ""); w.Code != http.StatusOK {
		t.Fatalf("sandbox suggest: %d %s", w.Code, w.Body)
	}
	// Approving a broken string is still blocked by QA (422, not 401).
	body := []byte(`{"text":"","status":"approved"}`)
	if w := do(t, h, http.MethodPut, base+"/strings/1/translations/de-DE", body, "application/json"); w.Code == http.StatusUnauthorized {
		t.Fatalf("sandbox review must not ask for credentials")
	}

	// Importing, and writes to any other project, still need the password.
	if w := do(t, h, http.MethodPost, base+"/import", nil, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("sandbox import must stay protected, got %d", w.Code)
	}
	if w := do(t, h, http.MethodPost, "/api/projects/ui/pretranslate?locale=de-DE", nil, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("non-sandbox writes must stay protected, got %d", w.Code)
	}
	if w := do(t, h, http.MethodPost, "/api/projects/sandbox-x/pretranslate?locale=de-DE", nil, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("malformed sandbox names must stay protected, got %d", w.Code)
	}

	if w := do(t, h, http.MethodGet, "/api/config", nil, ""); !strings.Contains(w.Body.String(), `"sandbox":true`) {
		t.Fatalf("config: %s", w.Body)
	}
}

func TestSandboxDisabledByDefault(t *testing.T) {
	h := newTestServerWith(t, Options{AdminPassword: "s3cret"})
	if w := do(t, h, http.MethodPost, "/api/sandbox", nil, ""); w.Code != http.StatusNotFound {
		t.Fatalf("sandbox endpoint should not exist when disabled, got %d", w.Code)
	}
}
