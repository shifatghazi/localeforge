// Package api exposes the pipeline as a REST API with Gin and serves the
// review UI.
package api

import (
	"crypto/subtle"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/shifatghazi/localeforge/internal/formats"
	"github.com/shifatghazi/localeforge/internal/service"
	"github.com/shifatghazi/localeforge/internal/store"
)

const maxUpload = 20 << 20 // 20 MB

// Options configures the router.
type Options struct {
	// AdminPassword, if set, protects every write endpoint (import, suggest,
	// review, pretranslate) with HTTP Basic auth as user "admin". Read
	// endpoints stay public, so a deployed demo can be browsed safely.
	AdminPassword string

	// Sandbox lets anonymous visitors create their own copy of the sample
	// project (POST /api/sandbox) and suggest, review and pre-translate in it
	// without the admin password. Importing and every other project stay
	// protected. Sandbox edits never reach the shared translation memory.
	Sandbox bool
}

// New builds the router. static holds the review UI (index.html, app.js).
func New(svc *service.Service, static fs.FS, opts Options) *gin.Engine {
	r := gin.New()
	r.Use(gin.Recovery())
	r.MaxMultipartMemory = maxUpload

	h := &handlers{svc: svc}
	auth := requireAdmin(opts.AdminPassword)
	// sandboxOrAdmin opens an endpoint to anonymous visitors, but only inside
	// their own sandbox project.
	sandboxOrAdmin := func(c *gin.Context) {
		if opts.Sandbox && service.IsSandboxProject(c.Param("project")) {
			c.Next()
			return
		}
		auth(c)
	}
	r.GET("/healthz", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })
	r.GET("/api/config", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"read_only_public": opts.AdminPassword != "", "sandbox": opts.Sandbox})
	})
	if opts.Sandbox {
		r.POST("/api/sandbox", func(c *gin.Context) {
			project, err := svc.NewSandbox(c.Request.Context())
			if err != nil {
				fail(c, http.StatusInternalServerError, err)
				return
			}
			c.JSON(http.StatusCreated, gin.H{"project": project})
		})
	}

	p := r.Group("/api/projects/:project")
	p.GET("/strings", h.listStrings)
	p.GET("/export", h.export)
	p.GET("/report", h.report)
	p.POST("/import", auth, h.importFile)
	p.POST("/strings/:id/suggest", sandboxOrAdmin, h.suggest)
	p.PUT("/strings/:id/translations/:locale", sandboxOrAdmin, h.review)
	p.POST("/pretranslate", sandboxOrAdmin, h.pretranslate)

	if static != nil {
		r.StaticFS("/ui", http.FS(static))
		r.GET("/", func(c *gin.Context) { c.Redirect(http.StatusFound, "/ui/") })
	}
	return r
}

type handlers struct{ svc *service.Service }

// requireAdmin checks HTTP Basic credentials in constant time. The 401
// carries WWW-Authenticate so browsers show their sign-in prompt.
func requireAdmin(password string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if password == "" {
			c.Next()
			return
		}
		user, pass, ok := c.Request.BasicAuth()
		userOK := subtle.ConstantTimeCompare([]byte(user), []byte("admin")) == 1
		passOK := subtle.ConstantTimeCompare([]byte(pass), []byte(password)) == 1
		if !ok || !userOK || !passOK {
			c.Header("WWW-Authenticate", `Basic realm="LocaleForge admin", charset="UTF-8"`)
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "this demo is read-only; editing requires the admin password"})
			return
		}
		c.Next()
	}
}

func fail(c *gin.Context, code int, err error) {
	c.AbortWithStatusJSON(code, gin.H{"error": err.Error()})
}

func statusFor(err error) int {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, service.ErrBlocked):
		return http.StatusUnprocessableEntity
	}
	return http.StatusInternalServerError
}

// POST /api/projects/:project/import  (multipart: file, optional locale)
func (h *handlers) importFile(c *gin.Context) {
	fh, err := c.FormFile("file")
	if err != nil {
		fail(c, http.StatusBadRequest, errors.New(`multipart field "file" is required`))
		return
	}
	if fh.Size > maxUpload {
		fail(c, http.StatusRequestEntityTooLarge, errors.New("file too large"))
		return
	}
	f, err := fh.Open()
	if err != nil {
		fail(c, http.StatusBadRequest, err)
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxUpload))
	if err != nil {
		fail(c, http.StatusBadRequest, err)
		return
	}
	res, err := h.svc.Import(c.Request.Context(), c.Param("project"), fh.Filename, data, c.PostForm("locale"))
	if err != nil {
		fail(c, http.StatusBadRequest, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// dataTablesColumns maps DataTables column indexes to sortable fields;
// keep in sync with the column order in web/static/app.js.
var dataTablesColumns = []string{"id", "context", "source", "", "status", ""}

// GET /api/projects/:project/strings
// Speaks the DataTables server-side protocol (draw, start, length,
// search[value], order[0][column], order[0][dir]) so the review table can
// page through tens of thousands of strings without loading them all.
func (h *handlers) listStrings(c *gin.Context) {
	start, _ := strconv.Atoi(c.DefaultQuery("start", "0"))
	length, _ := strconv.Atoi(c.DefaultQuery("length", "50"))
	if length <= 0 || length > 500 {
		length = 50
	}
	if start < 0 {
		start = 0
	}
	q := store.Query{
		Project: c.Param("project"),
		Locale:  formats.NormalizeLocale(c.Query("locale")),
		Status:  service.ParseStatus(c.Query("status")),
		Search:  strings.TrimSpace(c.Query("search[value]")),
		Offset:  start,
		Limit:   length,
		Desc:    c.Query("order[0][dir]") == "desc",
	}
	if col, err := strconv.Atoi(c.Query("order[0][column]")); err == nil && col >= 0 && col < len(dataTablesColumns) {
		q.OrderBy = dataTablesColumns[col]
	}
	page, err := h.svc.Store.QueryRows(c.Request.Context(), q)
	if err != nil {
		fail(c, http.StatusInternalServerError, err)
		return
	}
	rows := page.Rows
	if rows == nil {
		rows = []store.Row{}
	}
	draw, _ := strconv.Atoi(c.Query("draw"))
	c.JSON(http.StatusOK, gin.H{
		"draw":            draw,
		"recordsTotal":    page.Total,
		"recordsFiltered": page.Filtered,
		"data":            rows,
	})
}

func unitID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		fail(c, http.StatusBadRequest, errors.New("id must be an integer"))
		return 0, false
	}
	return id, true
}

// POST /api/projects/:project/strings/:id/suggest?locale=de-DE
func (h *handlers) suggest(c *gin.Context) {
	id, ok := unitID(c)
	if !ok {
		return
	}
	sug, err := h.svc.Suggest(c.Request.Context(), c.Param("project"), id, c.Query("locale"))
	if err != nil {
		fail(c, statusFor(err), err)
		return
	}
	c.JSON(http.StatusOK, sug)
}

type reviewBody struct {
	Text   string `json:"text"`
	Status string `json:"status" binding:"required"`
}

// PUT /api/projects/:project/strings/:id/translations/:locale  {"text": "...", "status": "approved"}
func (h *handlers) review(c *gin.Context) {
	id, ok := unitID(c)
	if !ok {
		return
	}
	var body reviewBody
	if err := c.ShouldBindJSON(&body); err != nil {
		fail(c, http.StatusBadRequest, err)
		return
	}
	t, err := h.svc.Review(c.Request.Context(), c.Param("project"), id, c.Param("locale"), body.Text, service.ParseStatus(body.Status))
	if errors.Is(err, service.ErrBlocked) {
		c.AbortWithStatusJSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error(), "issues": t.Issues})
		return
	}
	if err != nil {
		code := statusFor(err)
		if code == http.StatusInternalServerError && strings.HasPrefix(err.Error(), "invalid status") {
			code = http.StatusBadRequest
		}
		fail(c, code, err)
		return
	}
	c.JSON(http.StatusOK, t)
}

// POST /api/projects/:project/pretranslate?locale=de-DE&limit=50
func (h *handlers) pretranslate(c *gin.Context) {
	locale := c.Query("locale")
	if locale == "" {
		fail(c, http.StatusBadRequest, errors.New("locale is required"))
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	res, err := h.svc.Pretranslate(c.Request.Context(), c.Param("project"), locale, limit)
	if err != nil {
		fail(c, http.StatusInternalServerError, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// GET /api/projects/:project/export?locale=de-DE&format=ts|xliff
func (h *handlers) export(c *gin.Context) {
	locale := formats.NormalizeLocale(c.Query("locale"))
	format := c.DefaultQuery("format", "ts")
	if locale == "" {
		fail(c, http.StatusBadRequest, errors.New("locale is required"))
		return
	}
	if format != "ts" && format != "xliff" {
		fail(c, http.StatusBadRequest, errors.New("format must be ts or xliff"))
		return
	}
	data, err := h.svc.Export(c.Request.Context(), c.Param("project"), locale, format)
	if err != nil {
		fail(c, http.StatusInternalServerError, err)
		return
	}
	ext := map[string]string{"ts": "ts", "xliff": "xlf"}[format]
	name := safeName(c.Param("project")) + "_" + strings.ReplaceAll(locale, "-", "_") + "." + ext
	c.Header("Content-Disposition", `attachment; filename="`+name+`"`)
	c.Data(http.StatusOK, "application/xml; charset=utf-8", data)
}

// GET /api/projects/:project/report
func (h *handlers) report(c *gin.Context) {
	rep, err := h.svc.Report(c.Request.Context(), c.Param("project"))
	if err != nil {
		fail(c, http.StatusInternalServerError, err)
		return
	}
	c.JSON(http.StatusOK, rep)
}

// safeName keeps a filename header free of quotes and path characters.
func safeName(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '-' || r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return '_'
	}, s)
}
