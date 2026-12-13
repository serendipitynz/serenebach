---
title: Comments and spam controls
slug: comments-spam
order: 80
---

# Comments and spam controls

Serene Bach can accept reader comments per entry. You review, approve, hide, or delete them from the admin UI.

## Acceptance modes

How comments are handled is decided by the blog's **default comment mode** and each entry's **comment mode**.

| Mode | Behaviour |
|---|---|
| open — publish immediately | Comments that pass the spam checks are published immediately |
| moderated — queue for approval | Comments stay hidden until an admin approves them. Comments from an email address you approved before are approved automatically |
| closed — hide the form | The comment form and existing comments are hidden, and new comments are rejected |

### Default comment mode

**Comments > Settings > Default comment mode** sets the mode used by every entry whose comment mode is "default". The initial value is moderated. New blogs and anything spam-prone should stay moderated.

### Per-entry comment mode

The **Comment mode** field on the entry edit form offers "default", "open", "moderated" and "closed". New entries start on "default".

- A "default" entry follows the blog's default comment mode. The option names the current blog setting, e.g. "default (weblog: moderated)".
- An entry set to open, moderated or closed uses that mode whatever the blog setting is. For example, you can keep the blog closed and open just the entries you want comments on.
- Changing the blog's default comment mode changes every "default" entry at once. If you publish through a static rebuild, rebuild after changing it.
- You can change the comment mode of several entries at once from the entry list (see "Changing several entries at once" in [Writing and managing entries](entries)).

## Managing comments

The **Comments** screen filters by status:

- Pending
- Approved
- Hidden
- All

Click a comment body to see the author name, email, URL, IP address, and the full body in a modal.

## Spam protection

Some defenses are always on:

- A hidden field that catches automated submissions
- Rejection of submissions that arrive too quickly
- Per-IP throttling against rapid repeated posts
- Validation of URL fields and required inputs

You can layer additional defences via the admin UI:

## IP blacklist

Add one IP address or range per line:

```text
198.51.100.5
198.51.100.0/24
2001:db8::1
```

Matching submissions are silently dropped without persisting.

## Spam words

Banned words to check against the author name, email, URL, and body. One word per line:

```text
casino
viagra
```

A match silently drops the submission.

## Cloudflare Turnstile

To use Turnstile, set the following on the server:

```bash
SB_TURNSTILE_SITEKEY=0x4AAAAA...
SB_TURNSTILE_SECRET=0x4AAAAA...
```

When both are set, the comment form shows the Turnstile challenge.

## Likes and stamps

Apart from comments, entries can carry "likes" and "stamps". The four stamp kinds are `heart`, `laugh`, `wow`, and `party`.

If your template emits the matching tags, the buttons appear on the public page. Aggregate counts surface on the analytics screen.

## Related pages

- [Template editing](templates)
- [Publishing and screen settings](settings-publishing)
