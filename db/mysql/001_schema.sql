-- Source strings and translations (MySQL 8).
CREATE TABLE IF NOT EXISTS units (
    id        BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY,
    project   VARCHAR(100) NOT NULL,
    context   VARCHAR(255) NOT NULL,
    unit_key  TEXT         NOT NULL,
    key_hash  CHAR(64)     NOT NULL COMMENT 'sha256(context || 0x1f || unit_key)',
    source    TEXT         NOT NULL,
    comment   TEXT         NULL,
    max_len   INT          NOT NULL DEFAULT 0,
    UNIQUE KEY uq_units_project_key (project, key_hash),
    KEY idx_units_project_context (project, context)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS translations (
    unit_id    BIGINT       NOT NULL,
    locale     VARCHAR(35)  NOT NULL,
    text       TEXT         NOT NULL,
    status     ENUM('suggested', 'draft', 'approved', 'rejected') NOT NULL,
    origin     VARCHAR(100) NOT NULL,
    issues     JSON         NULL,
    qa_errors  INT          NOT NULL DEFAULT 0,
    updated_at DATETIME(6)  NOT NULL,
    PRIMARY KEY (unit_id, locale),
    KEY idx_translations_locale_status (locale, status),
    CONSTRAINT fk_translations_unit FOREIGN KEY (unit_id) REFERENCES units (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
