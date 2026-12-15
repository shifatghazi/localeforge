// Package config builds a Service from environment variables, shared by
// the API server and the worker.
package config

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/shifatghazi/localeforge/db"
	"github.com/shifatghazi/localeforge/samples"

	"github.com/shifatghazi/localeforge/internal/llm"
	"github.com/shifatghazi/localeforge/internal/qa"
	"github.com/shifatghazi/localeforge/internal/service"
	"github.com/shifatghazi/localeforge/internal/store"
	"github.com/shifatghazi/localeforge/internal/tm"
)

// Env returns the variable or a default.
func Env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// firstEnv returns the first non-empty variable among keys.
func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return ""
}

// EnvInt returns an integer variable or a default.
func EnvInt(key string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return n
	}
	return def
}

// Build creates the service. Drivers must be registered by the caller
// (blank imports of go-sql-driver/mysql and lib/pq in main).
//
//	MYSQL_DSN      e.g. lf:lf@tcp(localhost:3306)/localeforge?parseTime=true
//	PG_DSN         e.g. postgres://lf:lf@localhost:5432/tm?sslmode=disable
//	               (falls back to DATABASE_URL_UNPOOLED, POSTGRES_URL_NON_POOLING, DATABASE_URL,
//	               which Vercel's Neon integration sets)
//	               Both set:      MySQL stores strings, Postgres holds the translation memory.
//	               PG_DSN only:   Postgres holds everything (serverless deploys).
//	               Neither:       in-memory (local demo).
//	AUTO_MIGRATE   "true" to create Postgres tables on start (default true when PG_DSN only)
//	DEMO_SEED      "true" to load the sample files into empty projects on start
//	GLOSSARY       path to glossary JSON (default: the bundled sample glossary)
//	LLM_BASE_URL   OpenAI-compatible base URL (default https://api.x.ai/v1)
//	LLM_API_KEY    API key; empty = offline pseudo-translator
//	LLM_MODEL      chat model name (required when LLM_API_KEY is set)
//	EMBED_MODEL    embedding model; empty = local hash embedder
func Build() (*service.Service, func(), error) {
	var closers []func()
	cleanup := func() {
		for _, c := range closers {
			c()
		}
	}

	var g qa.Glossary
	var err error
	if path := os.Getenv("GLOSSARY"); path != "" {
		g, err = qa.LoadGlossary(path)
	} else {
		g, err = qa.ParseGlossary(samples.Glossary)
	}
	if err != nil {
		return nil, cleanup, err
	}
	svc := &service.Service{Glossary: g, SourceLang: Env("SOURCE_LANG", "en-US")}

	mysqlDSN := os.Getenv("MYSQL_DSN")
	// PG_DSN wins. Otherwise use the variables Vercel's Neon integration sets,
	// preferring the direct (unpooled) connection.
	pgDSN := firstEnv("PG_DSN", "DATABASE_URL_UNPOOLED", "POSTGRES_URL_NON_POOLING", "DATABASE_URL")

	var pg *sql.DB
	if pgDSN != "" {
		pg, err = open("postgres", cleanPostgresDSN(pgDSN))
		if err != nil {
			return nil, cleanup, err
		}
		closers = append(closers, func() { pg.Close() })
		if Env("AUTO_MIGRATE", strconv.FormatBool(mysqlDSN == "")) == "true" {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			err := db.MigratePostgres(ctx, pg)
			cancel()
			if err != nil {
				cleanup()
				return nil, func() {}, err
			}
			log.Print("postgres: schema up to date")
		}
		svc.Memory = &tm.PGVectorIndex{DB: pg}
		log.Print("translation memory: PostgreSQL/pgvector")
	} else {
		svc.Memory = &tm.MemoryIndex{}
		log.Print("translation memory: in-memory (set PG_DSN for pgvector)")
	}

	switch {
	case mysqlDSN != "":
		my, err := open("mysql", mysqlDSN)
		if err != nil {
			cleanup()
			return nil, func() {}, err
		}
		closers = append(closers, func() { my.Close() })
		svc.Store = &store.SQLStore{DB: my}
		log.Print("store: MySQL")
	case pg != nil:
		svc.Store = &store.PGStore{DB: pg}
		log.Print("store: PostgreSQL")
	default:
		svc.Store = store.NewMemoryStore()
		log.Print("store: in-memory (set MYSQL_DSN or PG_DSN to persist)")
	}

	client := &llm.Client{
		BaseURL:        Env("LLM_BASE_URL", "https://api.x.ai/v1"),
		APIKey:         os.Getenv("LLM_API_KEY"),
		Model:          os.Getenv("LLM_MODEL"),
		EmbeddingModel: os.Getenv("EMBED_MODEL"),
	}
	switch {
	case client.APIKey != "" && client.Model == "":
		cleanup()
		return nil, func() {}, fmt.Errorf("LLM_MODEL is required when LLM_API_KEY is set")
	case client.APIKey != "" || os.Getenv("LLM_BASE_URL") != "" && client.Model != "":
		svc.Translator = client
		log.Printf("translator: %s at %s", client.Model, client.BaseURL)
	default:
		svc.Translator = llm.PseudoTranslator{}
		log.Print("translator: offline pseudo-localizer (set LLM_API_KEY and LLM_MODEL for a real model)")
	}
	if client.EmbeddingModel != "" {
		svc.Embedder = llm.APIEmbedder{Client: client, Dims: tm.Dim}
	} else {
		svc.Embedder = tm.HashEmbedder{}
	}

	if os.Getenv("DEMO_SEED") == "true" {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		seeded, err := svc.Seed(ctx)
		cancel()
		if err != nil {
			log.Printf("demo seed failed: %v", err) // not fatal: the app still works
		} else if seeded {
			log.Print("demo: loaded sample files")
		}
	}
	return svc, cleanup, nil
}

// cleanPostgresDSN drops connection-string options that lib/pq does not
// understand. Hosted providers such as Neon add channel_binding=require;
// lib/pq would send it to the server as a runtime parameter and fail.
// TLS stays enforced through sslmode.
func cleanPostgresDSN(dsn string) string {
	if !strings.HasPrefix(dsn, "postgres://") && !strings.HasPrefix(dsn, "postgresql://") {
		return dsn
	}
	u, err := url.Parse(dsn)
	if err != nil {
		return dsn
	}
	q := u.Query()
	if q.Has("channel_binding") {
		q.Del("channel_binding")
		u.RawQuery = q.Encode()
		log.Print("postgres: ignoring channel_binding (unsupported by lib/pq); TLS still enforced by sslmode")
	}
	return u.String()
}

// open connects with retries so containers can start before their databases.
func open(driver, dsn string) (*sql.DB, error) {
	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(EnvInt("DB_MAX_CONNS", 10))
	db.SetConnMaxLifetime(30 * time.Minute)
	for i := 0; i < EnvInt("DB_CONNECT_RETRIES", 30); i++ {
		if err = db.Ping(); err == nil {
			return db, nil
		}
		time.Sleep(2 * time.Second)
	}
	db.Close()
	return nil, fmt.Errorf("%s: %w", driver, err)
}
