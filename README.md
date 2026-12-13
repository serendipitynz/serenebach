<a href="https://go.serenebach.net/"><img src="https://raw.githubusercontent.com/serendipitynz/serenebach/main/web/templates/admin/assets/sb_logo_dark.svg?sanitize=true" alt="Serene Bach" width="400"></a>

[![CI result](https://github.com/serendipitynz/serenebach/workflows/CI/badge.svg)](https://github.com/serendipitynz/serenebach/actions?query=workflow%3ACI)

---

A self-hostable Go weblog engine — a lighter path between WordPress and Hugo. Small to place, familiar to publish.

[![Admin tour (17s, no audio) — click for HD mp4](docs/assets/admin-tour.webp)](https://go.serenebach.net/screenshots/admin-tour.mp4)

🌐 **[go.serenebach.net](https://go.serenebach.net)** — features, screenshots, positioning
📄 Japanese: see [README.ja.md](README.ja.md)

## At a glance

- Single statically-linked Go binary, no CGO
- SQLite via [`modernc.org/sqlite`](https://modernc.org/sqlite) (pure Go) — no separate database server
- Runs as a long-lived HTTP server, **or** as a CGI program on traditional shared hosting
- Embedded admin UI, MCP server, and end-user help — nothing extra to deploy
- Static rebuild for hybrid hosting (CDN / static front, dynamic admin behind)
- Templates can reference uploaded JS and web font files alongside images and CSS
- Imports content from legacy Serene Bach v2 (flat-file) and v3 (SQLite) installations, and from a directory of markdown files with YAML front-matter
- Outbound webhooks (entry / comment / image events) for Slack / Discord / Zapier / n8n
- Upload and manage audio, documents, and movies alongside images in the library, with insertion into HTML or Markdown entries
- Auto-generated `sitemap.xml` and `robots.txt` for search-engine discoverability (toggle on/off in site settings)
- Per-entry and per-page SEO metadata: summary (`{entry_excerpt}`, SB3 `sum`-compatible, drives `<meta name="description">` / OG), canonical URL, and a `noindex` toggle that also drops the entry/page from `sitemap.xml`
- Full-text entry search at `/search?q=…` backed by a SQLite FTS5 trigram index — works for arbitrary-language substrings (including Japanese) and is shared with the admin entry list and MCP `search_entries`
- Bulk actions on the admin entry list (`POST /admin/entries/bulk`): change the comment mode, status or category of the checked entries, or delete them, in one go — each entry still checked against the user's edit / delete permission

## Quick start

Requires [Go](https://go.dev/doc/install) and [Task](https://taskfile.dev/installation/).

```bash
task dev    # serves on :8080 (auto-creates the dev DB on first request)
```

Open <http://localhost:8080/> in a browser. The first request to a database without an admin user redirects to **`/setup`**, where you create the administrator account and choose whether to insert a couple of sample entries. After that, the public site lives at `/` and the admin UI at `/admin/login`.

`task dev` also sets `SB_DEV=1`, which disables template and i18n caching so edits to `web/templates/admin/*.html` are reflected on the next request without restarting the server.

Prefer the CLI? `task seed` still works — it creates the dev DB and seeds an admin (`admin` / `changeme` by default; override via `SB_ADMIN_NAME` / `SB_ADMIN_PASSWORD`) without going through the browser flow.

A `.env` template ships at `.env.example`. Copy it to `.env` and fill in `SB_AI_SECRET` if you plan to enable the AI writing assists.

Server-mode HTTP timeouts and graceful shutdown have sensible defaults out of the box and can be tuned via `SB_READ_HEADER_TIMEOUT`, `SB_WRITE_TIMEOUT`, `SB_IDLE_TIMEOUT`, `SB_MAX_HEADER_BYTES`, and `SB_SHUTDOWN_TIMEOUT`. Set `SB_TZ` (e.g. `Asia/Tokyo`) to pin the timezone used for archive month/year boundaries and rendered entry dates so the same binary produces identical output regardless of the host clock. `SB_CSRF_MULTIPART_MAX_BYTES` (raw bytes, default `1048576`) caps how much of a multipart body the CSRF middleware will parse pre-authentication for no-JS fallback forms; JS upload paths send the token via the `X-CSRF-Token` header and bypass the cap entirely. See [docs/configuration.md](docs/configuration.md) for the full list.

The built-in analytics (`/admin/analytics`) records crawlers too, classed as search engines, AI crawlers, feed readers or suspected bots, and keeps the host name of an external referrer (never its path or query) and `utm_source`; no IP address or User-Agent string is stored. `SB_ANALYTICS_RETENTION_DAYS` (default `30`) limits only the raw `page_views` rows and the 404 counts: per-day PV, UV and traffic-source totals are rolled up into the `analytics_daily*` tables and kept indefinitely. Upgrading adds the `agent_class`, `source_class`, `referrer_host` and `utm_source` columns to `page_views`; when analytics lives in a separate `SB_ANALYTICS_DB` file, that file is upgraded on startup. The dashboard charts daily page views and visitors, compares them with the previous period, and links each top entry to a per-entry page (`/admin/analytics/entries/{id}`) with its daily views and traffic sources. It also lists the URLs answered with 404 (reader and crawler hits per path, from `analytics_not_found`); a 404 the web server answers for a static rebuild is not seen. Pages served from a static rebuild are recorded when the template carries the `{analytics_beacon}` tag, which posts to `/analytics/beacon` on the same host. See [First-party analytics](docs/architecture.md#first-party-analytics).

Run `serenebach --version` to print the version of the binary you have on disk and exit. The flag works even when the database or environment configuration is missing or broken, so it is safe to use for identifying a freshly unpacked build.

## Docker

```bash
# Build
docker build -t serenebach .

# Run: start the server and open http://localhost:8080/setup to create the admin user
docker run -d -p 8080:8080 -v serenebach-data:/home/nonroot/data serenebach

# Or seed via CLI with an explicit password
docker run --rm -v serenebach-data:/home/nonroot/data -e SB_ADMIN_PASSWORD=<secret> serenebach seed
```

Or use the bundled `docker-compose.yml`:

```bash
docker compose up -d
```

### Pre-built images (GHCR)

Official container images are published to GitHub Container Registry (`ghcr.io/serendipitynz/serenebach`).

```bash
docker pull ghcr.io/serendipitynz/serenebach:latest

docker run -d -p 8080:8080 -v serenebach-data:/home/nonroot/data ghcr.io/serendipitynz/serenebach:latest
```

Available tags:
- `latest` — most recent build on the default branch
- Release tags (`4.0.0-beta.N`, `4.0.0`, …) — see the [GitHub Releases page](https://github.com/serendipitynz/serenebach/releases) for the current version
- `main` — tip of the `main` branch

For production, prefer a pinned release tag over `latest`. See [docs/deployment.md](docs/deployment.md) for QNAP Container Station and VPS deployment examples.

Behind a reverse proxy or CDN, list every proxy in front of the binary in `SB_TRUSTED_PROXIES`. The visitor's IP (used by the login attempt limit, the comment IP blocklist and likes/stamps) is the rightmost `X-Forwarded-For` address that is not on that list; `X-Real-IP` is not read. See [Behind a reverse proxy](docs/deployment.md#behind-a-reverse-proxy).

## Quality checks

CI runs the same checks on every push and pull request:

- `task lint` — runs `golangci-lint` against `.golangci.yml` (covers `staticcheck` plus the project lint set, including `gocyclo` at a cap of 15) and fails on any `//nolint:gocyclo`. The cap is a design rule rather than a lint preference — a function over the limit gets split, not excused — so the per-site opt-out is banned outright. It uses the `golangci-lint` on `PATH`, which must be v2.15.0 or newer (the pin in `.github/workflows/ci.yml`); older builds cannot read Go 1.27.3's export data and fail every package with a `typecheck` error
- `task lint:js` — runs `biome lint .` against the admin JavaScript using `biome.json`. Install with `brew install biome` or download a binary from [biome releases](https://github.com/biomejs/biome/releases); it is a standalone Rust binary, so no Node runtime or `node_modules` is involved. Only `style/useBlockStatements` is enabled, which requires braces on every control-flow body. Scope is `*.js`; inline `<script>` in the HTML templates is not covered, because biome's HTML parser rejects `html/template` `{{...}}` actions. CI pins the biome version, this target uses whatever is on `PATH` — compare `biome --version` with the pin in `.github/workflows/ci.yml` if the two disagree
- `task test` — runs `go test ./...`
- `task cover` — runs the suite with cross-package coverage (`-coverpkg=./...`) and prints the total; `task cover:html` opens the HTML report, `task cover:html:file` writes it to `coverage.html` for headless use

## Companion tools

| Tool | What it does |
|---|---|
| `./bin/serenebach mcp serve` | Start the MCP server over stdio for Claude Code / Cursor / Zed |
| `./bin/serenebach backup` | Create a consistent ZIP snapshot of the database, images, and templates. Optional `--include-analytics` and `--include-public` flags |
| `task build-proxy` | Build the MCP OAuth proxy (`bin/mcp-oauth-proxy`) — bridges ChatGPT's OAuth-only MCP client to Serene Bach's Bearer-token `/mcp` endpoint. See `cmd/mcp-oauth-proxy/README.md` for env vars and ChatGPT configuration. |

## Documentation

| Topic | Link |
|---|---|
| Public + admin URL reference | [docs/url-map.md](docs/url-map.md) |
| Environment variables, flags, `task` shortcuts | [docs/configuration.md](docs/configuration.md) |
| Deployment modes (HTTP server / CGI / static rebuild / Docker) | [docs/deployment.md](docs/deployment.md) |
| Migrating from Serene Bach v2 / v3 | [docs/importing-legacy-sb.md](docs/importing-legacy-sb.md) |
| Importing from a directory of markdown files | [docs/importing-markdown.md](docs/importing-markdown.md) |
| Stack overview + design notes (CSRF, anti-spam, OG cards, analytics, …) | [docs/architecture.md](docs/architecture.md) |
| End-user help (also served at `/admin/help` from the running binary) | [docs/help/](docs/help/) |

## License

[MIT](LICENSE). See the file for the full text.

### Third-party assets

The Open Graph card renderer embeds **Noto Sans JP** (Medium) — © 2014, 2015 Adobe Systems Incorporated, with Reserved Font Name "Source" — redistributed unmodified under the [SIL Open Font License 1.1](internal/og/assets/NotoSansJP-LICENSE.txt). Noto Sans JP is built from Adobe's Source Han Sans; "Noto" is a trademark of Google Inc. The license text ships next to the font and inside every release archive.

The admin UI bundles the **Ace** editor (`ajaxorg/ace`, © 2010 Ajax.org B.V., [BSD 3-Clause](web/templates/admin/assets/ace/LICENSE)). The copyright notices and full license texts for Ace and for **every Go module compiled into the binary** — direct and indirect dependencies alike, as reported by `go list -deps ./cmd/serenebach` — are collected in [THIRD-PARTY-NOTICES.txt](THIRD-PARTY-NOTICES.txt), which is bundled into every release archive. Regenerate it from the module cache when the binary's dependencies change.
