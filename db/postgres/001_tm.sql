-- Translation memory for retrieval-augmented generation (PostgreSQL + pgvector).
CREATE EXTENSION IF NOT EXISTS vector;

CREATE TABLE IF NOT EXISTS tm_entries (
    id         BIGSERIAL PRIMARY KEY,
    locale     TEXT        NOT NULL,
    source     TEXT        NOT NULL,
    target     TEXT        NOT NULL,
    embedding  vector(256) NOT NULL,  -- must equal tm.Dim
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (locale, source)
);

-- Approximate nearest-neighbour search on cosine distance.
CREATE INDEX IF NOT EXISTS idx_tm_embedding ON tm_entries USING hnsw (embedding vector_cosine_ops);
CREATE INDEX IF NOT EXISTS idx_tm_locale ON tm_entries (locale);
