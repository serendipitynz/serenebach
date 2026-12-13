# Architecture and design notes

The "how it works under the hood" reference. Useful for contributors, operators auditing security/perf, and anyone curious about the trade-offs the Go port made.

## Stack

- **Go** — single statically-linked binary, no CGO
- **SQLite** via [`modernc.org/sqlite`](https://modernc.org/sqlite) (pure Go) — no external DB
- [`chi`](https://github.com/go-chi/chi) router + `html/template` for the admin UI
- [`goose`](https://github.com/pressly/goose) migrations, embedded into the binary and applied on startup
- A faithful Go port of the original `sb::Template` engine so existing Serene Bach templates render unchanged
- [`go-task`](https://taskfile.dev/) for dev workflows (optional but handy)

## Requirements

- Go 1.27.5 or newer — the version on `go.mod`'s `go` line. CI, the Docker image and `task release` all build with exactly that version
- SQLite CLI (`sqlite3`) — only for peeking at the database; not a runtime dependency
- Optional: `task` (go-task) if you want the shorthand commands
- Optional: Python 3 — only if you want to serve the static build locally

---

## Sections

- [CSRF protection](#csrf-protection)
- [Comments and anti-spam](#comments-and-anti-spam)
- [Templates and design settings](#templates-and-design-settings)
- [SB3 template compatibility](#sb3-template-compatibility)
- [Reactions: likes + stamps](#reactions-likes--stamps)
- [Open Graph cards](#open-graph-cards)
- [Entry body formats](#entry-body-formats)
- [File uploads](#file-uploads)
- [First-party analytics](#first-party-analytics)
- [AI integration](#ai-integration)
- [MCP server](#mcp-server)

---

## CSRF protection

Every non-GET request carries a double-submit CSRF token. On every response the server ensures an `sb_csrf` cookie is set; every form (both admin and public) embeds the same value as a hidden `csrf_token` input. Mismatches are rejected with `403` before the handler runs.

This is belt-and-suspenders with `SameSite=Lax` on every cookie we set: the cookie covers the common cases, the token catches the corners (cross-subdomain cookie leaks, older-browser quirks, iframe embedding). There's no per-site setup — the cookie is minted on the first GET.

For reader-facing POSTs (comments, likes, stamps), an additional **same-origin guard** rejects requests whose `Origin` / `Referer` header doesn't match the configured base URL or `SB_PUBLIC_ALLOWED_ORIGINS`. This makes embed-from-anywhere XSRF attempts fail even if a token leaks.

Reverse-proxy deployments should set `SB_TRUSTED_PROXIES` to every proxy in front of the binary. `internal/clientip` reads `X-Forwarded-For` only when the connecting peer is on that list, walks it from the right past the listed proxies, and takes the first address that is not on it; a value that does not parse as an IP falls back to the peer. An entry is never taken for its position alone — the leftmost one in particular — because proxies such as nginx append to whatever the client sent, and `X-Real-IP` is not read, because nothing shows whether a proxy set it. The resolved IP feeds the login attempt limit, the comment blocklist and rate limit, the stored comment IP, and like/stamp dedup.

## Comments and anti-spam

Comment behaviour is driven by an *effective mode*, one of:

- `open` — submissions are published immediately after passing spam checks.
- `moderated` — submissions sit in a queue; the admin approves them in `/admin/comments?status=waiting`. Returning commenters whose email has already been approved once are auto-approved ("trust memory").
- `closed` — the comment area (form and existing comments) is not rendered and POSTs are rejected.

Each entry carries `entries.comment_mode`: `default`, or one of the three modes above. `default` resolves to the per-weblog `weblogs.comment_mode` (labelled "default comment mode" in the admin UI; `moderated` on a new weblog); any other value overrides the weblog for that entry in either direction, so a closed weblog can still open one entry. New entries start on `default`. `domain.Entry.EffectiveCommentMode` is the single place that resolves the two, and the public form, the POST handler, the starting message status and static rebuild all go through it. Migration 0055 replaced the earlier boolean `accept_comments` with `1 → default` and `0 → closed`, which keeps every entry's outcome unchanged.

SB2 / SB3 had no weblog-wide policy: each entry's `acm` (0 refused / 1 published / 2 held for approval) decided it, seeded from the author's profile. The importer maps the lowest-id administrator's profile default to the weblog mode and each `acm` to the entry mode (see [importing-legacy-sb.md](importing-legacy-sb.md)).

A bundled pipeline drops bot-driven noise with no per-site setup:

1. A hidden honeypot field and a minimum form-lifetime check reject the most obvious drive-by submissions silently.
2. A per-IP sliding-window rate limit caps submissions at 3 per minute.
3. Per-weblog banned-words list (`weblogs.spam_words`, newline-separated; lines starting with `#` are treated as comments). Matches trigger a silent reject.
4. Per-weblog IP blacklist (`weblogs.ip_blacklist`) accepts both exact addresses and CIDR ranges (v4 + v6). Blocked IPs are silently dropped before the comment ever reaches the DB.

**Size caps**: every reader-facing POST (comment / like / stamp) reads at most 64 KiB of body through `http.MaxBytesReader`. Within a comment, the body is capped at 5000 bytes, the name at 256, the email at 254 and the URL at 2048 (all after trimming whitespace). An oversized comment is redirected back to the form with the usual error message; an oversized stamp POST gets `413`. SB3 had no per-field caps, only a whole-request ceiling shared with image uploads (15 MB by default).

**Cloudflare Turnstile (optional)**: set both `SB_TURNSTILE_SITEKEY` and `SB_TURNSTILE_SECRET`. When configured, the comment form renders the CF challenge widget and the POST handler verifies tokens against `challenges.cloudflare.com/turnstile/v0/siteverify`. Leaving either variable empty disables the feature entirely — no widget, no verify call, no remote dependency.

Commenters can opt into a prefill cookie via the `次回のために…記憶する` checkbox on the form; that stores their name, email, and url in `sb_name` / `sb_email` / `sb_url` cookies so the next visit shows the fields already filled in.

## Templates and design settings

Templates are edited in the browser at `/admin/templates`. The sidebar entry is labelled **デザイン** (the URL stayed `templates` for compatibility — it's now an umbrella for template-related design settings rather than just a template list). This is distinct from the **テンプレート編集** sidebar shortcut (`/admin/templates/active/edit`), which jumps straight into editing the currently-active template. Importing or otherwise creating a template happens here, under **デザイン**, not from that shortcut. The page has these tabs (left to right):

- **Templates** — every template row with activate / delete / export / reorder (drag the ≡ handle). Deleting the currently-active template is refused so the public site always has something to render. New templates are created either by **Import** (below) or by **Save as** on an existing template; there is no blank-template button.
- **Settings** — pin a template per route family. Archive (year / month / category / tag) pages use the archive pin when set; profile pages use the profile pin when set; everything else stays on the active template.
- **Import** — upload an SB3 `template.txt` (multipart/mixed bundle with base.html / style.css / optional entry.html / binary assets). Each imported asset lands under `SB_TEMPLATE_DIR/<new_id>/`.
- **OG card** — the blog-wide default OG card background and text colour. Per-entry overrides on the entry editor take precedence.
- **Custom Tags** — CRUD for user-defined `{custom_*}` tags (name → value), expanded wherever the tag appears in a template.

Per-template assets (logos, background images, CSS, JavaScript, web fonts, etc.) upload to the same editor via drag-and-drop. They are served read-only at `/template/<template_id>/<filename>`, and the sbtemplate tag `{site_parts}` resolves to that prefix for the currently-rendered template so HTML / CSS can reference them as `{site_parts}logo.png`.

Export reproduces the bundle as a downloadable `template.txt` — exported files round-trip through the parser and through the legacy SB3 template importer.

## SB3 template compatibility

The engine carries a compatibility layer so imported SB3 templates render without hand-editing the markup:

- **`/profile/{id}/`** populates SB3's `profile_area` block with `{profile_name}` / `{profile_description}` / `{user_*}`. Users with `list_visible=0` return 404.
- **`/sb.cgi?mode=…`** is a legacy shim that redirects every SB3 URL shape to the native route. `mode=comment` POSTs 307-forward (body preserved) to `/entry/{eid}/comment` so imported comment forms keep working.
- **`{subcategory_list}`** emits the nested `<ul>` tree it did in SB3 (the early Go port left it empty).
- **`{site_rsd}`** resolves to `/rsd.xml` — the discovery XML is served, though the advertised XML-RPC API is not implemented.
- **sbtext formatter** — format values `sbtext` / `1` / `2` expand the minimal SB3 subset (paragraphs, URL autolink, `''strong''` / `'''italic'''`, `[label|URL]` bracket links).
- **Template lint** — imports surface warnings for unsupported tags / blocks (`trackback_*`, `amazon_*`, `comment_iconform`, …) in `Report.Warnings` and on the editor's status panel.
- **`{user_name}` breaking change** — it now returns the **login name** (SB3 semantics). Use `{user_disp_name}` for the display name. `{user_login}` is an alias of `{user_name}`.

Intentionally unsupported (flagged by lint, not implemented): `{site_mobile}`, `{comment_icon}` / `comment_iconform`, the trackback family, amazon-affiliate tags.

## Reactions: likes + stamps

Every entry carries two per-visitor reaction counters:

- **Like** — single-kind thumbs-up, `POST /entry/{id}/like`. Dedup via `(entry, fingerprint)` unique index + per-entry cookie. Exposed in templates as `{entry_likes_count}` / `{entry_like_url}`.
- **Stamps** — four emoji reactions (heart ❤ / laugh 😂 / wow 😮 / party 🎉) via `POST /entry/{id}/stamp` with `kind=<name>`. Dedup via `(entry, stamp_kind, fingerprint)` so one visitor can attach multiple kinds to the same entry but not stack the same kind. Denormalised total exposed as `{entry_stamps_count}` + per-kind breakdowns as `{entry_stamps_heart}`, `{entry_stamps_laugh}` etc. `{entry_stamp_url}` is the POST target.

Admin analytics (`/admin/analytics`) shows PV / いいね / スタンプ as three sortable columns on the Top 10 listing — click a header to re-rank. The sort mode persists via `?sort=views|likes|stamps`.

## Open Graph cards

Every published entry gets a 1200×630 PNG card at `<SB_IMAGE_DIR>/og/<entry_id>.png`. The card is regenerated on entry create / update (server mode) and removed on delete. The default template emits the standard meta tags in `<head>`:

```html
<meta property="og:title" content="{entry_title}">
<meta property="og:image" content="{entry_og_image}">
<meta property="og:image:width" content="{entry_og_image_width}">
<meta property="og:image:height" content="{entry_og_image_height}">
<meta property="og:type" content="article">
<meta name="twitter:card" content="summary_large_image">
```

The renderer is pure Go — Noto Sans JP (Medium) and the SB default background image are embedded into the binary, so cards work on a fresh install without any runtime asset path config.

**Customisation:**

- Blog-wide background and text colour at `/admin/templates/og`. Off-aspect backgrounds are centre-cropped (CSS `object-fit: cover` semantics); text colour applies to both the entry title and the site name.
- Per-entry override on the entry editor (`OG カード背景` field).
- Resolution priority at render time: entry → weblog → embedded default. Decode failures silently fall through.

**CGI mode note:** `cgi.Serve` buffers the entire response before writing to stdout, so the memory spike during PNG encoding can OOM-kill shared-hosting processes. To avoid this, auto-regeneration on save is disabled in CGI mode. Operators can still generate cards explicitly via the **OG カードを生成** button on the entry editor, which posts to `POST /admin/entries/{id}/og` and returns a small JSON payload so the buffer stays tiny.

Static rebuild mirrors `<SB_IMAGE_DIR>` (including `og/`) into `<OutDir>/img/`, so a statically-deployed site carries the cards alongside the HTML.

## Entry body formats

Every entry carries a `format` field that decides how the stored body and 追記 get turned into HTML. The admin entry form exposes the choice via a dropdown alongside Status / Category / 投稿日時.

- **HTML** (default): the stored bytes are emitted verbatim. This preserves every entry from before the format choice was introduced — nothing is reformatted.
- **Markdown**: rendered by [goldmark](https://github.com/yuin/goldmark) with GFM (tables / task lists / strikethrough) and bare-URL autolinking. Raw `<script>` etc. inside a Markdown body is escaped — if you need literal HTML, store the entry as HTML format instead.
- **sbtext**: a minimal subset of the SB3 Hatena-style notation — paragraph splitting on blank lines, URL autolink, `[text|URL]` shortcut, `''emph''` / `'''italic'''` inline markers. Imported SB3 entries authored as `1` / `2` / `sbtext` map here so they keep their original look; richer SB3 features (headings, tables, footnotes) intentionally remain out of scope.

The format choice is per-entry, so a blog can mix HTML legacy posts with new Markdown drafts without a migration.

## File uploads

The admin UI includes a drop-zone gallery at `/admin/images` (labelled "ライブラリ" in the UI). Drag one or more files onto the zone (or click to pick from the OS dialog) and they land in `SB_IMAGE_DIR` under a `YYYY/MM/<slug>-<shortid>.<ext>` layout. The upload is served read-only at `/img/<stored_path>`.

| Kind     | Extensions              | MIME types                              |
| -------- | ----------------------- | --------------------------------------- |
| image    | `.png`, `.jpg`, `.gif`, `.webp` | `image/png`, `image/jpeg`, `image/gif`, `image/webp` |
| audio    | `.mp3`, `.ogg`, `.m4a`  | `audio/mpeg`, `audio/ogg`, `audio/mp4`  |
| document | `.pdf`, `.txt`, `.md`   | `application/pdf`, `text/plain`, `text/markdown` |
| movie    | `.mp4`, `.webm`         | `video/mp4`, `video/webm`               |

- **MIME detection**: `http.DetectContentType` on the first 512 bytes, with extension-based normalisation for edge cases (`text/plain` + `.md` → `text/markdown`, `video/mp4` + `.m4a` → `audio/mp4`, `application/ogg` + `.ogg` → `audio/ogg`). The browser's `Content-Type` header is *not* trusted.
- **Size cap**: `SB_UPLOAD_MAX_MB`, default 10 MB. Both the pre-flight `Content-Length` check and `http.MaxBytesReader` enforce the ceiling.
- **Thumbnails**: generated for images only in pure Go (`image/jpeg`, `image/png`, `image/gif`, `golang.org/x/image/webp` + `golang.org/x/image/draw`). No cgo, no vips — the single-binary story stays intact. Longest edge is capped at 240 px. Non-image kinds get an inline SVG icon instead.
- **Editor integration**: the entry form has a *ファイルを挿入* button that opens a picker showing every upload. Clicking one inserts the appropriate tag (`<img>`, `<audio>`, `<video>`, or `<a download>` for HTML entries; Markdown image/link syntax for Markdown entries) at the textarea cursor. Dragging a file straight onto the textarea uploads *and* inserts in one step.
- **Static rebuild**: `SB_IMAGE_DIR` is mirrored into `<SB_REBUILD_OUT>/img/` during rebuild so a static deployment carries its media alongside the HTML.
- **CSRF**: uploads go through the global middleware. The drop-zone JS sends `X-CSRF-Token`; the no-JS fallback `<form enctype="multipart/form-data">` submits a hidden `csrf_token` field.

Admin can scope per-author delete: regular-tier users may only remove files they uploaded themselves; power and admin can remove any.

### Outbound webhooks

- **Events** — `entry.published`, `entry.updated`, `comment.approved`, and `image.uploaded`.
- **`image.uploaded` fires only for image uploads** (`kind == image`). Audio, document, and movie uploads do not trigger this event (a future `file.uploaded` event may be added once the contract is designed).

## First-party analytics

Every public page a reader opens is logged to a `page_views` table so the admin dashboard (`/admin/analytics`) can show pageviews, unique and returning visitors, top entries, who opened pages (readers vs crawlers), where readers came from, and a daily breakdown. The design is intentionally first-party and privacy-leaning:

- No IP addresses and no User-Agent strings are stored. Each row carries only the visitor cookie, the path / entry id, the client class, the inflow class, the referring host and `utm_source`.
- **Referrers are kept as a host name only.** For a referrer outside the weblog the host is stored (lower-cased, `www.` dropped); its path and query are discarded, so search words in a referrer URL never reach the DB. Browsers already send only the origin on cross-site navigation by default (`strict-origin-when-cross-origin`), so little is lost. A referrer on the weblog's own host — the request's `Host`, the `weblogs.base_url` loaded at startup, or an origin in `SB_PUBLIC_ALLOWED_ORIGINS` — is navigation inside the site and stores no host. Google does not pass search words, so the dashboard cannot show them.
- **Visitors are identified by cookie.** Each visitor gets an opaque random cookie (`sb_visitor_id`, HttpOnly, 1-year TTL); a value that is not in the minted format (22 base64url characters) is replaced. This keeps arbitrary strings out of the DB; it does not prove the server issued the value, so a client can still pick its own well-formed id. A daily-salted hash of IP and User-Agent was considered and rejected: it loses returning visitors across days and collapses every visitor into one whenever `SB_TRUSTED_PROXIES` is wrong behind a CDN.
- **Unique visitors count only cookies that came back.** A client that never keeps cookies — most crawlers — gets a new id on every request and would add one visitor per page. So the headline UV counts a visitor id only once a later request (any request, the page's stylesheet included) has sent it back; those ids are kept in `analytics_returned_visitors`. A reader who opens one page and leaves still counts, because the browser sends the cookie back when it fetches the page's CSS. The dashboard shows the count of every id beside it as the upper bound.
- **Crawlers are recorded, not dropped**, under a class judged from the User-Agent: `human`, `search` (Googlebot, Bingbot, …), `ai` (GPTBot, ClaudeBot, PerplexityBot, CCBot, … — kept apart from search engines because the weblog serves `llms.txt`), `feed` (Feedly, Inoreader, …) and `bot` (generic bot markers, fetch libraries, headless browsers, and any UA that does not open with `Mozilla/`). A client that disguises itself as a browser still lands in `human`. Pageview, visitor, top-entry and inflow numbers on the dashboard count `human` only; the client breakdown shows every class.
- **Inflow classes** come from the referring host, then `utm_source`: `search`, `social`, `referral` (any other site), `direct` (no referrer), `internal` (the weblog's own host). Rows recorded before 0056 carry `unknown`.
- Only GETs the handler answered with `200` and a `text/html` body are counted. The decision is made on the finished response, so uploaded images (`/img/*`), feeds, `sitemap.xml`, `llms.txt`, redirects and 404s never count, whatever their path.
- Requests from a logged-in user (the blog's own authors checking a post) are not counted.
- `/admin/*`, static assets, and POST requests are never counted.

**Statically served pages.** A static rebuild served by nginx, Apache or a CDN never reaches the middleware. A template that carries `{analytics_beacon}` gets a small inline script in the rebuilt HTML only, which posts the page URL and `document.referrer` with `navigator.sendBeacon` to `/analytics/beacon`. The endpoint sits with the comment / like / stamp POSTs behind `SameOriginGuard` (outside CSRF, since static HTML cannot carry a token) and after the analytics middleware, so the visitor cookie works as for any other request. The path is recorded the way the middleware would record it: the base path and the path part of `weblogs.base_url` are stripped, a trailing `index.html` is dropped, and paths the middleware never counts (`/admin/*`, assets) are refused, since the body is client-supplied. The client class still comes from the request's User-Agent and the inflow from the posted referrer and the page's `utm_source`. Choices behind it:

- **The dynamic render leaves the tag empty.** The middleware already records a dynamic page, so a script there would count every view twice. Emitting it only from the rebuild keeps the middleware the single recorder on the dynamic side, crawlers and no-JS readers included; making the beacon the recorder everywhere was rejected because it would drop exactly those.
- **The endpoint URL is built like the comment form's action** (`weblogs.base_url`, else the base path). Serving static files from a different origin than the binary is not supported yet: the beacon would need a separate dynamic base URL, and third-party cookies would not carry the visitor id anyway.
- On statically served pages, crawlers and readers without JavaScript are not recorded, and a reader who opens a single page is not counted in the headline UV, because the stylesheet request that would bring the cookie back goes to the static server.

**Daily aggregates.** Finished days are rolled up from `page_views` into `analytics_daily` (day, path, entry id, client class, inflow class, PV, UV, returned UV), `analytics_daily_totals` (day, client class, PV, UV, returned UV — UV cannot be summed across paths, so the site-wide figure has its own table) and `analytics_daily_referrers` (day, client class, inflow class, host, `utm_source`, PV). These are kept forever; only the raw rows expire. `analytics_meta.rolled_through` records the last day rolled up, and every report reads the daily tables up to that day and the raw rows after it. The rollup runs before each retention sweep (so a day is never deleted before it is copied) and when the dashboard loads; day boundaries follow `SB_TZ`. The headline UV and returning-visitor cards need raw rows, so for a window longer than the retention they are counted over the retained days and say so.

**Dashboard.** The daily PV and UV chart is inline SVG built on the server (`internal/handler/admin/analytics_chart.go`): no chart library, no script, and the hover readout is a native `<title>` on a full-height band per day. Days without views are drawn as zeros so the x axis stays evenly spaced in time. The UV line is the per-day count of visitors whose cookie came back.

The comparison with the previous period sets the window shown against the same number of days just before it. It compares reader PV and **unique visitors per day**, not the headline UV: unique visitors over a whole period need raw rows, which a previous period past the retention no longer has, while per-day UV is kept in `analytics_daily_totals` forever. Today is still in progress, so the current period ends on a partial day.

The per-entry page (`/admin/analytics/entries/{id}`) shows the entry's daily reader PV and its inflow classes from `analytics_daily` plus the raw rows, so both outlive the retention. It draws no per-entry UV: adding up the daily rows of every path and inflow class the entry was reached by would count a reader twice. Referring hosts and `utm_source` come from raw rows only, because `analytics_daily_referrers` is kept per site, not per entry; when the window outruns the retention the page says from which day they are counted.

**URLs not found.** The same middleware counts a public GET answered with 404 into `analytics_not_found`, one row per day, path and client class, so a scanner sending thousands of misses adds hits rather than rows. The path is refused when it is over 1 KiB, not valid UTF-8 or carries a control character, the same rule as the beacon's. Misses never reach `page_views` or any page view report. There is no rollup: the list is for finding links to fix or redirect now, so the retention sweep deletes rows past `SB_ANALYTICS_RETENTION_DAYS` outright. The dashboard puts paths readers hit first, because a crawler probing for `/wp-login.php` is noise and a reader following a dead link is a link to fix. A static rebuild has no 404 the binary answers — the web server does — so a statically served site lists only the misses that reach the dynamic side.

The schema is defined twice: by goose migrations for the main DB, and by `Store.ensureSchema` for a separate `SB_ANALYTICS_DB` file, which also upgrades a file created by an older version. A test compares the two.

Defaults:

- **Retention**: 30 days of raw `page_views` rows. Override with `SB_ANALYTICS_RETENTION_DAYS` (any positive integer; `0` keeps rows forever). Old rows are deleted by an in-request sweep — no cron required: each recorded pageview has a 1 in 100 chance of running it. A random draw rather than a write counter, because under CGI every request is a new process and a counter would never reach 100. The sweep rolls finished days up first and never deletes rows of a day not rolled up yet. The daily aggregates are not affected.
- **Storage**: the main application DB. Point `SB_ANALYTICS_DB` at a separate SQLite file when you want to keep analytics away from the weblog content (useful for fast backups of just the blog).
- **Enable/disable**: on by default. Set `SB_ANALYTICS_DISABLED=1` to turn off recording and the dashboard together.

## AI integration

Optional. The admin UI ships a writing assist that hooks into the entry editor (rewrite / continue / summarise / suggest title / suggest tags) and into image upload (auto alt-text generation). Disabled until the operator sets `SB_AI_SECRET` on the server — that secret is hashed with SHA-256 to derive an AES-256-GCM key, which encrypts each user's saved provider API key. Per-user provider config lives under `/admin/profile` (model + API key) and `/admin/settings/ai` (operator-side config).

Provider model is pluggable. Current implementations live under `internal/ai/` — adding a new one is a single-file drop-in.

## MCP server

Serene Bach exposes its content via the [Model Context Protocol](https://modelcontextprotocol.io/) so AI agents (Claude Desktop, Cursor, Zed, etc.) can browse and write entries.

- **stdio transport** — `./serenebach mcp serve`. Runs on the same machine as the agent, no token required.
- **HTTP transport** — `POST /mcp` with `Authorization: Bearer <token>`. Tokens are minted from `/admin/settings/ai` (admin only); each token has a scope (`read` / `write`) and a bound "acts-as" user id used for write attribution.

Tools:

- **Read**: `list_entries`, `get_entry`, `search_entries`, `list_categories`, `list_tags`, `get_analytics`, `list_images`.
- **Write** (write-scope tokens only): `create_entry`, `update_entry`, `publish_entry`, `upload_image`.

Every write operation lands in an audit log (`mcp_audit_log` in the main DB; redirect to a separate file via `SB_MCP_AUDIT_DB`). The admin AI 設定 tab surfaces recent rows with the calling token, acting user, tool name, target, and timestamp.

## Outbound webhooks

Serene Bach can POST a JSON payload to operator-specified URLs when domain events fire — entry publish / update / delete, comment received / approved, image uploaded (image kind only). Designed as the cheapest integration surface: a single binary still, no queue, no daemon.

- **`image.uploaded` fires only for image uploads** (`kind == image`). Audio, document, and movie uploads do not trigger this event (a future `file.uploaded` event may be added once the contract is designed).

- **Configuration** — `/admin/settings/webhooks` (requires `power_user` role). Each subscription has a URL, an optional HMAC-SHA256 secret, a per-event checkbox grid, a payload-format selector, and an active toggle. Up to 50 subscriptions per weblog.
- **Payload formats** — `envelope` (default) sends the full nested JSON (`id` / `event` / `timestamp` / `weblog` / `data`). `flat` applies the [slack.dev recommendation](https://slack.dev/flatten-json-for-workflow-builder/): nested keys are joined with `_` and array indices participate in the path (`data.title` → `data_title`, `data.tags[0]` → `data_tags_0`). The flat payload additionally embeds a one-line human-readable summary under `text` (Slack Incoming Webhooks) and `content` (Discord Incoming Webhooks), so a single subscription works as a direct Slack / Discord channel post and as a Slack Workflow Builder trigger (which reads each flat key as a variable). Slack and Discord both silently ignore unknown top-level keys, so the same body satisfies all three receivers.
- **Dispatch mode** — server mode fans out per delivery on a goroutine (10 s `http.Client` timeout). CGI mode dispatches synchronously inside the request with a 3 s timeout, because goroutines die with the process. `SB_WEBHOOKS_DISABLED=1` cuts every dispatch to a no-op.
- **Signing** — when `secret` is set, payloads ship with `X-SB-Signature: sha256=<hex>`, the HMAC-SHA256 of the request body. Helpers `webhook.Sign` / `webhook.Verify` use constant-time comparison.
- **SSRF guard** — `webhook.ValidateURL` rejects non-http(s) schemes, loopback (`127.x`, `::1`, `localhost`), link-local, multicast, and RFC1918 private ranges before the HTTP client opens a connection. Redirects are not followed.
- **Persistence** — `webhooks` and `webhook_deliveries` (migration `0046_webhooks.sql`). Each attempt logs one delivery row with status code, transport error, and timestamps; the dispatcher prunes anything past the most recent 200 entries per subscription.
- **Privacy** — comment payloads carry `commenter` name and a 240-rune `body_excerpt` only. Email and IP are intentionally omitted.

Static rebuild does not fire webhooks — the design treats `entry.published` as "an admin pressed save with status=published", which is the dynamic path. A subsequent `task build-site` re-emits HTML but is not itself a publication event.
