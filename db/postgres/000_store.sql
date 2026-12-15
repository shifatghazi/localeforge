-- Source strings and translations (PostgreSQL). Used when the app runs on
-- Postgres alone, e.g. a serverless deploy with Neon.
CREATE TABLE IF NOT EXISTS units (
    id        BIGSERIAL PRIMARY KEY,
    project   TEXT     NOT NULL,
    context   TEXT     NOT NULL,
    unit_key  TEXT     NOT NULL,
    key_hash  CHAR(64) NOT NULL,  -- sha256(context || 0x1f || unit_key)
    source    TEXT     NOT NULL,
    comment   TEXT     NULL,
    max_len   INT      NOT NULL DEFAULT 0,
    UNIQUE (project, key_hash)
);
CREATE INDEX IF NOT EXISTS idx_units_project ON units (project, id);

CREATE TABLE IF NOT EXISTS translations (
    unit_id    BIGINT      NOT NULL REFERENCES units (id) ON DELETE CASCADE,
    locale     TEXT        NOT NULL,
    text       TEXT        NOT NULL,
    status     TEXT        NOT NULL CHECK (status IN ('suggested', 'draft', 'approved', 'rejected')),
    origin     TEXT        NOT NULL,
    issues     JSONB       NULL,
    qa_errors  INT         NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (unit_id, locale)
);
CREATE INDEX IF NOT EXISTS idx_translations_locale_status ON translations (locale, status);
