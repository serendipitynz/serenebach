---
title: Writing and managing entries
slug: entries
order: 20
---

# Writing and managing entries

Create entries from **New Entry** and edit them from **Entries**. You can leave older HTML entries as-is and write new ones in Markdown — formats are chosen per entry.

## Body formats

| Format | Description | When to use |
|---|---|---|
| HTML | Renders the HTML you typed verbatim | Migrating older entries, fine-grained markup |
| Markdown | Headings, links, tables, etc. via Markdown syntax | Day-to-day writing |
| sbtext | Limited subset of the SB3 lightweight syntax | Displaying entries imported from SB3 |

HTML is the most flexible but the markup you type ships straight to the public page. If you let untrusted contributors author entries, prefer Markdown.

## Extra Markdown syntax

Markdown entries support the following on top of standard Markdown.

### Ruby (furigana)

The notation common on Japanese novel sites, written the same way as in the Japanese Novel Ruby plugin for Obsidian.

| Write | Result |
|---|---|
| `｜文章《ぶんしょう》` | "ぶんしょう" as ruby over "文章" |
| `\|文章《ぶんしょう》` | The same with a half-width bar |
| `長い文章《ぶんしょう》` | Without a bar, the ruby goes over the run of kanji right before `《` ("文章" here) |
| `《《傍点》》` | Emphasis dots (・) over each character |

- The base text runs from the bar to `《`. Use a bar whenever the base contains hiragana, katakana or other non-kanji characters.
- The bar can be left out only when the base is all kanji (including `々` `〆` `〇` `ヶ`).
- Inside a table a half-width `|` is a cell separator. **Use the full-width `｜` for ruby inside tables.**
- A half-width `|` followed by a space, or written as `\|`, does not start ruby.
- Readers without ruby support, such as many feed readers, show it as "文章（ぶんしょう）".

### Definition lists

Put a description on the line after a term, starting with `: `, to get a term/description list (`<dl>`).

```
Serene Bach
: A weblog tool from the CGI era
```

A term can have several descriptions.

### Notes

A line starting with `// ` (`//` followed by a space) becomes a note paragraph (`<p class="note">`), which the `.note` style in SB3 templates picks up unchanged.

```
// Prices are as of October 2026.
// They may change.
```

- Consecutive `// ` lines form one note, with a line break after each line.
- A line such as `//example.com`, with no space after `//`, is not a note.

## HTML tags allowed in Markdown

Markdown entries normally drop raw HTML (it is replaced with `<!-- raw HTML omitted -->`). The tags below are the exception: written inside running text, they are kept.

| Tag | Use | Attributes kept |
|---|---|---|
| `<q>` | Short inline quotation | `cite` (URL of the source) |
| `<cite>` | Title of a work or source | none |
| `<abbr>` | Abbreviation | `title` (the expansion) |
| `<dfn>` | Term being defined | `title` |
| `<kbd>` | Keyboard input | none |
| `<sub>` / `<sup>` | Subscript / superscript | none |
| `<mark>` | Highlighted text | none |
| `<ins>` / `<del>` | Inserted / deleted text | `cite`, `datetime` |

Example: `She said <q cite="https://example.com/interview">keep going</q> at the end.`

- Attributes not listed (`class`, `style`, `onclick`, …) are removed.
- `cite` is kept only when it is a URL starting with `http://` or `https://`.
- Other tags such as `<b>`, `<small>` and `<span>` are still dropped. Use Markdown's `**bold**` / `*italic*` instead.
- A tag on a line by itself is treated as an HTML block rather than inline HTML, and is dropped. Write it inside a sentence.

## Body and "more"

The body is the main content shown on the entry page and (in part) on listings.

The "more" section holds a longer continuation that's revealed on the individual entry page. It corresponds to SB3's "entry continuation". Templates with a sequel block render this only for entries that have a "more" payload.

## Main fields

| Field | Description |
|---|---|
| Title | Used in listings, the entry page, feeds, and the OG card |
| Category | The entry's primary classification. One per entry |
| Tags | Cross-cutting labels for browsing. Multiple per entry |
| Status | Draft / Published / Closed |
| Posted at | The timestamp shown on the entry. Future dates are allowed |
| Slug | A short URL component used in place of the numeric ID |
| Keywords | Used for `<meta name="keywords">` in supported templates. Lives in the "Metadata & search engines" group |
| Summary | The text used for `<meta name="description">` and the OG description (`{entry_excerpt}`). When empty it is auto-generated from the body (up to 200 chars), falling back to the title when the body is empty too |
| Canonical URL | Point search engines at a different canonical location (e.g. when syndicated from elsewhere). Absolute `http(s)://` URLs only; nothing is emitted when empty |
| Hide from search engines | When on, emits `<meta name="robots" content="noindex,follow">` for the entry and drops it from `sitemap.xml`. The entry itself stays published on the site |
| OG card background | Override the social-share card background per entry. After saving, use the **Generate OG card** button to rebuild it manually |

## Entry status

| Status | Behaviour on the public site |
|---|---|
| Draft | Hidden from the public site. Previewable from the admin UI |
| Published | Visible on the public site, in feeds, and (when enabled) in llms.txt |
| Closed | Hidden from the public site. Use this to retract a previously published entry |

If you set a future posted date on a published entry, the entry uses that timestamp. When publishing statically, run a rebuild at the time you want the entry to surface.

## Slug

A slug lets the entry URL use a short readable name instead of the numeric ID.

Example: `my-first-post`

Allowed characters are lowercase letters, digits, and hyphens. Non-ASCII slugs are not supported. When the slug is empty, the URL falls back to the numeric ID.

## Inserting images

Use **Insert image** in the editor toolbar to drop in an image you've already uploaded. Dragging an image file directly onto the body area uploads and inserts it in one step.

HTML entries get an `<img>` tag; Markdown entries get the Markdown image syntax.

## Flat pages

**Flat pages** are standalone content pages independent of entries. Use them for `/about`, `/privacy`, or any page that should not appear in listings, archives, or feeds.

Flat page characteristics:

- Not shown on the home page, category pages, archives, or feeds
- No categories, tags, comments, or "more" section
- Custom URL path (e.g. `/about`, `/service/pricing`)
- Per-page template selection (falls back to the active template)
- OG cards can be generated just like entries

Paths may contain lowercase letters, digits, hyphens, and slashes. System-reserved paths such as `/entry` and `/admin` are rejected.

## Pinned entries

Tick **Pinned** in the entry editor to float the entry to the top of the home page and category archives. Use it for announcements, featured posts, or anything you want to keep visible.

Where pinning takes effect:

- Home page and category archive: pinned entries float to the top
- Monthly and tag archives, feeds (RSS / Atom): **no effect** (normal date order)
- Individual entry page, prev / next navigation: no effect

When several entries are pinned, they appear at the top in the usual newest-first order, followed by the rest of the listing in the usual date order.

Pinned entries always group at the very front of the listing. If you pin more entries than fit on a single page, the overflow continues onto page 2 and beyond. In practice, keep the number of pinned entries within one page worth of entries.

For templates, pinned entries expose the `{entry_pinned}` tag (value `pinned` or empty) and the `pinned_entry` block. See [Templates](templates) for details.

## Entry list

The **Entries** list supports title search and status filtering. Click a title to open the editor. The arrow opens the public page in a new tab for published entries.

### Changing several entries at once

Tick the checkboxes at the left of the entry list, choose an action from **With selected entries** above the list, and press **Apply** to change every selected entry at once. The checkbox in the header row selects every entry on the current page.

| Action | What it does |
| --- | --- |
| Change comment mode | Sets the entries' comment mode to "default", "open", "moderated" or "closed" |
| Change status | Switches between published, draft and closed |
| Change category | Moves the entries to the chosen category, or to uncategorized |
| Delete entries | Deletes the selected entries after a confirmation dialog. Deleted entries cannot be restored |

- After the action, the list shows how many entries changed. Entries already in the requested state are not counted.
- Regular users can change only their own entries. Entries you may not edit, and entries someone else deleted first, stay as they are and are counted separately.
- With "auto-rebuild on publish" enabled, the static rebuild runs once, after the whole action. Deleted entries' HTML files leave the static output directory in that rebuild (or in the next manual rebuild when auto-rebuild is off).
- Webhooks are sent per entry, as when you edit entries one at a time: publishing a draft sends `entry.published`, changing a published entry sends `entry.updated`, and deleting sends `entry.deleted`.

For example, before switching the blog's default comment mode, you can set your older entries to closed in one go.

## Related pages

- [Categories and tags](categories-tags)
- [Library](images)
- [Preview mode](preview)
