---
title: Appendix
slug: appendix
order: 200
---

# Appendix

Operational notes you'll consult periodically.

## Backups

All Serene Bach data (the SQLite database, uploaded files, template assets) can be exported into a single ZIP archive.

### The `backup` subcommand

```bash
./serenebach backup --out ./backup-2026-05-23.zip
```

Main options:

| Flag | Default | Description |
|---|---|---|
| `--out <path>` | `backup-YYYY-MM-DD-HHMMSS.zip` | Output path (`-` for stdout) |
| `--include-analytics` | off | Include analytics / MCP audit DBs (only when stored separately) |
| `--include-public` | off | Include static rebuild output |
| `--exclude <names>` | (none) | Omit `images` and/or `templates` |
| `--quiet` | off | Suppress progress output |

Archive contents:

```
backup-2026-05-23-093045.zip
├── manifest.json
├── db/
│   ├── serenebach.db        ← Consistent snapshot via VACUUM INTO
│   ├── analytics.db         ← Only with --include-analytics + separate file
│   └── mcp_audit.db         ← Same as above
├── img/                     ← Uploaded files
├── templates/               ← Template assets
└── public/                  ← Only with --include-public
```

The ZIP file is created with `0o600` permissions. When running under CGI, `--out` must be given explicitly.

### Restoring

There is no `restore` subcommand yet. Restore manually:

1. Unzip the archive
2. Place `db/serenebach.db` at the desired location
3. Copy `img/`, `templates/`, and `public/` as needed
4. Run `./serenebach migrate`

### Backing up directly

If you prefer not to use the `backup` subcommand, at minimum back up these three:

- The SQLite database
- The contents of `SB_IMAGE_DIR`
- The contents of `SB_TEMPLATE_DIR`

A naive copy of a live SQLite file can be inconsistent. Use SQLite's `.backup` instead:

```bash
sqlite3 /var/lib/serenebach/blog.db ".backup /backup/blog.db"
```

The image and template directories can be backed up with a regular file copy or `rsync`.

## Common environment variables

| Variable | Description |
|---|---|
| `SB_DB` | Path to the SQLite database |
| `SB_BASE_PATH` | Deployment sub-path (e.g. `/sb/`) |
| `SB_DEV` | Set to `1` for development mode (disables template caching, etc.) |
| `SB_ADMIN_NAME` | Admin user name created during seed |
| `SB_ADMIN_PASSWORD` | Admin password created during seed |
| `SB_ADMIN_EMAIL` | Admin email created during seed |
| `SB_SEED_NO_SAMPLES` | Set to `1` to skip sample entries during seed |
| `SB_IMAGE_DIR` | Where uploaded files are stored |
| `SB_TEMPLATE_DIR` | Where template assets are stored |
| `SB_REBUILD_OUT` | Where the static rebuild writes output |
| `SB_UPLOAD_MAX_MB` | Per-file upload size cap |
| `SB_TURNSTILE_SITEKEY` | Cloudflare Turnstile site key |
| `SB_TURNSTILE_SECRET` | Cloudflare Turnstile secret |
| `SB_ANALYTICS_DISABLED` | Set to `1` to stop recording analytics |
| `SB_ANALYTICS_DB` | Path to a separate analytics SQLite database |
| `SB_ANALYTICS_RETENTION_DAYS` | How many days of raw analytics rows and of the "URLs not found" list to keep. Daily totals (PV, UV, traffic sources) stay after that |
| `SB_AI_SECRET` | Master secret for encrypting AI configuration API keys |
| `SB_MCP_AUDIT_DB` | Path to a separate SQLite file for the MCP write-tool audit log |
| `SB_TRUSTED_PROXIES` | Every reverse proxy / CDN in front of the binary, as CIDRs (comma-separated). The visitor's IP is the rightmost `X-Forwarded-For` address not on this list |
| `SB_PUBLIC_ALLOWED_ORIGINS` | Additional origins permitted on reader-facing POSTs (comments, likes, stamps) |

The admin Settings screen surfaces some of these values for reference.

## How HTML format is treated

Choosing HTML as the entry format ships your body verbatim onto the public page. This is consistent with SB3's behaviour.

It's convenient when only trusted users can author entries, but it's not appropriate for sites that accept entries from arbitrary contributors. In a multi-author setup, decide who gets entry-creation rights and which formats they're allowed to use.

## Logs

Serene Bach logs to standard error. Under a long-running supervisor, view logs through that supervisor:

```bash
journalctl -u serenebach
```

Under CGI, check the web server's error log instead.

## When you can't log in

If you've lost the admin password, take a backup first, then inspect the user data in the database.

If the deployment is fresh, you can rerun `seed` to recreate the initial admin user. Make sure rerunning won't disturb existing users or data first.

## When the OG card looks stale

Saving an entry usually refreshes its OG card image. If a social network is still showing an old card, it's likely the social network's own cache.

You can also regenerate a card manually from the entry editor using the **Generate OG card** button. In CGI deployments this is the only way an OG card gets written to disk, because auto-generation on save is disabled to avoid OOM kills.

Changing the blog-wide OG background or text colour kicks off a regeneration that takes a moment. For static deployments, run a rebuild as well.

## Checking the version

The footer of the admin UI shows the Serene Bach version. Include it in bug reports.

## License

The Go port of Serene Bach itself is published under the MIT licence. For details — including the licences of the bundled third-party assets (font, editor) and the Go libraries used — see [License and third-party notices](license).

## Related pages

- [License and third-party notices](license)
- [Getting started](getting-started)
- [Migrating from SB2 / SB3 and feature differences](sb3-migration)
- [Static rebuild and publishing](rebuild-publishing)
