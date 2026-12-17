# LocaleForge

[![ci](https://github.com/shifatghazi/localeforge/actions/workflows/ci.yml/badge.svg)](https://github.com/shifatghazi/localeforge/actions/workflows/ci.yml)

**Live demo: [localeforge-pi.vercel.app](https://localeforge-pi.vercel.app)**. Every visitor gets their own sandbox: a private copy of the sample vehicle UI strings (German) where you can suggest, edit, approve and export without signing in. Try making a translation too long for its button and approving it. The shared projects stay read-only; to view the Release Notes, type `release-notes` in the project box and pick `fr-FR`.

**A localization pipeline for over-the-air (OTA) vehicle firmware.** LocaleForge takes UI strings and Release Notes from Qt Linguist (`.ts`) and XLIFF files, suggests translations with an LLM grounded in a translation memory (RAG), checks every string against release-blocking QA rules, gives reviewers a fast review table, and exports only approved strings back to the formats the firmware build uses.

It is built for one failure mode in particular: a translation that breaks the car's UI. That includes a dropped `%1` that crashes string formatting, a German label that overflows its button, or a feature name that got translated. LocaleForge catches all three before they reach the fleet.

```
Go (Gin) · MySQL · PostgreSQL + pgvector · RAG / vector embeddings / semantic search · LLM prompt engineering
jQuery + DataTables + Bootstrap · Python · Docker Compose · Jenkins · Qt Linguist (.ts) · XLIFF · i18n
```

## Architecture

```mermaid
flowchart LR
    subgraph Sources
        TS[".ts (Qt Linguist)<br/>vehicle UI"]
        XLF[".xlf (XLIFF)<br/>Release Notes"]
    end
    TS & XLF -->|import| API["Go API (Gin)"]
    API --> MySQL[("MySQL<br/>strings + translations")]
    API -->|embed + search| PG[("Postgres + pgvector<br/>translation memory")]
    API -->|grounded prompt| LLM["LLM<br/>(Grok / any OpenAI-compatible)"]
    LLM -->|answer| QA{"QA checks"}
    QA -->|fail: feed issues back| LLM
    QA -->|pass| MySQL
    Worker["Worker<br/>(batch pre-translation)"] --> API
    UI["Review UI<br/>jQuery + DataTables"] <-->|server-side paging| API
    API -->|approved only| Export[".ts / .xlf export"]
    Export --> Gate["l10n-check<br/>Jenkins gate"] --> Build["Firmware build"]
```

### The suggestion pipeline

1. **Retrieve (RAG):** the source string is embedded and the closest *approved* translations for the target locale are pulled from pgvector using cosine similarity on an HNSW index.
2. **Reuse exact matches:** if the identical English string was already approved on another screen, it is reused verbatim. That keeps wording consistent across the UI and costs no model call.
3. **Prompt:** the model gets the string, screen context, developer note, character budget, placeholders to keep, glossary rules (required terms and do-not-translate names) and the retrieved reference translations.
4. **Verify and self-correct:** the answer goes through the same QA rules as human edits. If it fails (for example, it dropped a placeholder or ran past the length limit), the specific failures go back to the model for another attempt.
5. **Review:** suggestions are never shipped automatically. A reviewer approves them, and approval is blocked while release-blocking QA errors remain. Approved strings feed the translation memory, so the next suggestions improve.

### QA rules (`internal/qa`)

| Rule | Severity | Catches |
|---|---|---|
| `placeholder_mismatch` | error | `%1`, `%L1`, `%n`, `%s`, `%.1f`, `{name}` missing, added or altered (reordering is allowed) |
| `tag_mismatch` | error | broken `<b>…</b>`, `<br/>` markup |
| `too_long` | error | text over the UI budget (`maxlen=N` in the `.ts` comment, or XLIFF `maxwidth`), counted in characters, not bytes |
| `do_not_translate` | error | feature names, units (`kWh`), `Wi-Fi`, `Bluetooth` altered |
| `empty` | error | blank translation |
| `glossary` | warning | approved terminology not used |
| `whitespace` | warning | leading/trailing whitespace differs |
| `untranslated` | warning | identical to source (ignores strings that are only units and placeholders) |

## Quick start

**Fully offline, no Docker:** in-memory storage, with a pseudo-localizer standing in for the LLM.

```bash
go mod tidy                 # first run: downloads Gin and the DB drivers, writes go.sum
make run                    # http://localhost:8080
```

Import `samples/vehicle_ui_de.ts` in the UI, click **Pre-translate missing**, then review.

**Full stack:**

```bash
cp .env.example .env        # optional: add LLM_API_KEY and LLM_MODEL
docker compose up --build   # API, worker, MySQL, Postgres/pgvector
```

**Use a real model.** Any OpenAI-compatible endpoint works:

| Provider | `LLM_BASE_URL` | Notes |
|---|---|---|
| xAI Grok | `https://api.x.ai/v1` (default) | set `LLM_API_KEY`, `LLM_MODEL` |
| OpenAI | `https://api.openai.com/v1` | set `EMBED_MODEL` for API embeddings |
| Ollama (local, free) | `http://localhost:11434/v1` | `LLM_MODEL=llama3.1`, no key needed |

Without `EMBED_MODEL`, the translation memory uses a built-in hashed word and character-trigram embedder (256 dimensions). It handles near-duplicate UI strings well and keeps the stack runnable offline.

## Deploy for free (Vercel + Neon)

The live demo runs on exactly this setup. The server is a standard Go HTTP server, so Vercel's Go preset runs it from `cmd/server/main.go`, listening on `$PORT`. Neon provides free Postgres with pgvector. When only a Postgres connection string is set, LocaleForge keeps both the strings and the translation memory in that one database, and creates its own tables on start.

1. **Vercel.** Import the GitHub repo at [vercel.com/new](https://vercel.com/new). `vercel.json` already selects the Go preset and a build command that resolves dependencies, so no local build is needed.
2. **Database.** In the Vercel project, open **Storage → Create Database → Neon** (free plan) and connect it to the project. Leave the connection name empty and leave per-deployment branches off. The integration adds `DATABASE_URL` / `DATABASE_URL_UNPOOLED`, and the app uses the unpooled one automatically. To use your own Postgres instead, set `PG_DSN`.
3. **Environment variables** (Project → Settings → Environment Variables):

   | Variable | Value |
   |---|---|
   | `PG_DSN` | optional: a Postgres connection string, if you aren't using the Neon integration |
   | `ADMIN_PASSWORD` | a long random password. Reads stay public; writes need `admin` + this password |
   | `DEMO_SEED` | `true`, to load the sample files into empty projects |
   | `DEMO_SANDBOX` | `true`, to give each visitor a private, editable copy of the sample project. Sandbox edits never reach the shared translation memory, and importing stays admin-only |
   | `DB_MAX_CONNS` | `3`, to keep serverless instances from exhausting the free plan's connections |

   Leave `LLM_API_KEY` unset for a free, public demo; the offline pseudo-localizer handles suggestions. If you add a real model key, keep `ADMIN_PASSWORD` set so strangers can't spend your credits.
4. **Redeploy** (Deployments → ⋯ → Redeploy) so the new variables take effect, then open the URL. The first request after an idle period is slower while Neon's compute wakes up.

Not on Vercel: the background worker and Docker Compose. Serverless platforms don't run always-on processes, so use the **Pre-translate missing** button instead. For the full stack with MySQL and the worker, use `docker compose up` locally or any container host.

## API

| Method | Path | Purpose |
|---|---|---|
| `POST` | `/api/projects/:project/import` | multipart `file` (.ts/.xlf), optional `locale` |
| `GET` | `/api/projects/:project/strings` | DataTables server-side protocol (`draw`, `start`, `length`, `search[value]`, `order[0][…]`) plus `locale`, `status` |
| `POST` | `/api/projects/:project/strings/:id/suggest?locale=` | RAG + LLM suggestion with QA self-correction |
| `PUT` | `/api/projects/:project/strings/:id/translations/:locale` | `{"text","status"}`; returns `422` + issues if approval is blocked |
| `POST` | `/api/projects/:project/pretranslate?locale=&limit=` | batch suggestions for missing strings |
| `GET` | `/api/projects/:project/export?locale=&format=ts\|xliff` | approved strings only; the rest fall back to source |
| `GET` | `/api/projects/:project/report` | coverage, QA errors, release readiness, automation reliability |

With `ADMIN_PASSWORD` set, the `POST` and `PUT` endpoints require HTTP Basic auth (user `admin`). The browser prompts for it from the UI.

## CI: the localization gate

`cmd/l10n-check` runs the QA rules over translation files and exits non-zero on any release-blocking error, so a firmware pipeline can refuse to pick up a broken translation:

```
$ go run ./cmd/l10n-check -glossary samples/glossary.json samples/bad/vehicle_ui_de_broken.ts
...ERROR [placeholder_mismatch] ChargingScreen / "Charge limit set to %1%" -> "Ladelimit wurde erfolgreich eingestellt": placeholders differ...
...ERROR [too_long] ChargingScreen / "Open Charge Port" -> "Ladeanschlussklappe jetzt öffnen": 32 characters exceeds the UI limit of 20
...ERROR [do_not_translate] SoftwareUpdate / "Connect to Wi-Fi to download updates" -> "Mit WLAN verbinden, ...": "Wi-Fi" must stay untranslated
FAIL: fix the errors above before these translations ship
```

Flags: `-strict` turns warnings into errors. `-require-complete` fails on any untranslated or unapproved string (use it for release branches).

`tools/pseudolocalize.py` builds a pseudo-locale (`[Öþéñ Çĥåŕĝé Þöŕţ~~]`) that keeps placeholders, markup and glossary terms intact. It also flags strings whose English source already uses more than 75% of their length budget. Both the Jenkinsfile and GitHub Actions run these steps.

## Project layout

```
cmd/server        Gin API + embedded review UI
cmd/worker        background pre-translation
cmd/l10n-check    CI quality gate
internal/formats  Qt .ts and XLIFF 1.2 parse/write
internal/qa       QA rules and glossary
internal/tm       translation memory: embedders, in-memory and pgvector indexes
internal/llm      prompt building, OpenAI-compatible client, pseudo-translator
internal/store    MySQL, PostgreSQL and in-memory stores
internal/service  the pipeline (import, suggest, review, export, report)
internal/api      HTTP handlers
web/static        jQuery + DataTables + Bootstrap review table
db/               MySQL and Postgres schemas (embedded for auto-migration)
samples/          sample files (embedded for demo seeding)
tools/            Python pseudo-localizer
```

## Testing

```bash
make test     # unit + HTTP tests (go test -race ./...)
make gate     # localization gate on the samples
```

The tests cover format round-trips, every QA rule, retrieval ranking and locale isolation, prompt grounding, the self-correction loop, exact-match reuse, approval blocking, export filtering, health reporting, and the HTTP API end to end.

## Roadmap

- Plural forms: `.ts` `numerus="yes"` with per-language plural rules (CLDR)
- Screenshot context per string, so translators see where text lands
- Slack or Jira alerts when a locale's QA errors rise before a release cutoff
- Integration tests against MySQL and pgvector with testcontainers
- A Release Notes workflow: draft in English, then fan out to every locale
