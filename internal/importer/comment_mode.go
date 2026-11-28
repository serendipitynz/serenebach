package importer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/serendipitynz/serenebach/internal/domain"
)

// sbEditCommentIndex is the position of the `comment` option inside a SB
// user's `edit` column (`:`-separated). SB2 and SB3 share the layout:
// _sandbox/sb2/lib/sb/Data/User.pm and _base/lib/sb/Data/User.pm both
// declare 'comment' => 3.
const sbEditCommentIndex = 3

// sbAdminStat is SB's `stat` value for an administrator. Lower is more
// privileged in both versions.
const sbAdminStat = "0"

// legacyProfileCommentMode maps the `comment` option of a SB profile to
// a weblog comment mode. SB had no weblog-wide comment policy: the option
// seeded each new entry's acm, where 0 refused comments, 1 published them
// and 2 held them for approval — the same three outcomes as the Go
// weblog modes. ok is false when the option is missing or not one of the
// three values SB's profile form could save.
func legacyProfileCommentMode(edit string) (domain.CommentMode, bool) {
	fields := strings.Split(edit, ":")
	if len(fields) <= sbEditCommentIndex {
		return "", false
	}
	switch strings.TrimSpace(fields[sbEditCommentIndex]) {
	case "0":
		return domain.CommentClosed, true
	case "1":
		return domain.CommentOpen, true
	case "2":
		return domain.CommentModerated, true
	}
	return "", false
}

// legacyEntryCommentMode maps a SB entry's acm to the entry's comment
// mode. An acm that matches weblogMode becomes CommentDefault, so the
// imported entries keep following the weblog the way SB's entries
// followed the profile default they were created with, while the
// exceptions keep their own setting.
//
// Values other than 0 / 1 / 2 follow Perl's numeric comparison, which is
// how SB read the column: Content.pm and Receipt.pm test `acm == 0` and
// `acm == 2`, and an empty or non-numeric acm compares equal to 0. So it
// is closed, and any other number publishes like 1.
func legacyEntryCommentMode(acm string, weblogMode domain.CommentMode) domain.CommentMode {
	mode := domain.CommentOpen
	n, err := strconv.Atoi(strings.TrimSpace(acm))
	switch {
	case err != nil || n == 0:
		mode = domain.CommentClosed
	case n == 2:
		mode = domain.CommentModerated
	}
	if mode == weblogMode {
		return domain.CommentDefault
	}
	return mode
}

// weblogCommentModeInTx reads the weblog's comment mode inside the import
// transaction, after applyLegacyCommentMode may have changed it.
func weblogCommentModeInTx(ctx context.Context, tx *sql.Tx, wid int64) (domain.CommentMode, error) {
	var mode string
	if err := tx.QueryRowContext(ctx, `SELECT comment_mode FROM weblogs WHERE id = ?`, wid).Scan(&mode); err != nil {
		return "", fmt.Errorf("importer: read weblog comment mode: %w", err)
	}
	return domain.CommentMode(mode), nil
}

// sb3EntryHasACM reports whether the source's sb_entry carries entry_acm.
// Every SB3 release defines it; the check keeps hand-built or trimmed
// sources importable, with their entries following the weblog.
func sb3EntryHasACM(ctx context.Context, src *sql.DB) (bool, error) {
	rows, err := src.QueryContext(ctx, `PRAGMA table_info(sb_entry)`)
	if err != nil {
		return false, fmt.Errorf("importer: inspect sb_entry: %w", err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return false, err
	}
	found := false
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return false, fmt.Errorf("importer: scan sb_entry info: %w", err)
		}
		for i, c := range cols {
			if c != "name" {
				continue
			}
			if name, ok := vals[i].(string); ok && name == "entry_acm" {
				found = true
			}
		}
	}
	return found, rows.Err()
}

// applyLegacyCommentMode writes the administrator's profile default into
// the weblog's comment mode. found is false when the source has no
// administrator, in which case the weblog is left as it was. The lowest
// administrator id is used when several exist: id 0 is the account SB
// creates at install time and refuses to delete.
func applyLegacyCommentMode(ctx context.Context, tx *sql.Tx, targetWID int64, edit string, found bool, report *Report) error {
	if !found {
		return nil
	}
	mode, ok := legacyProfileCommentMode(edit)
	if !ok {
		report.Warnings = append(report.Warnings,
			"administrator profile has no readable comment setting; leaving the weblog's default comment mode unchanged")
		return nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE weblogs SET comment_mode = ? WHERE id = ?`, string(mode), targetWID); err != nil {
		return fmt.Errorf("importer: apply comment mode: %w", err)
	}
	return nil
}

// readSB3AdminEdit returns the `user_edit` of the lowest-id administrator.
// A source without sb_user is treated as having no administrator.
func readSB3AdminEdit(ctx context.Context, src *sql.DB) (string, bool, error) {
	var n int
	if err := src.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'sb_user'`).Scan(&n); err != nil {
		return "", false, fmt.Errorf("importer: look up sb_user: %w", err)
	}
	if n == 0 {
		return "", false, nil
	}
	var edit string
	err := src.QueryRowContext(ctx, `
		SELECT COALESCE(user_edit, '') FROM sb_user
		WHERE CAST(user_stat AS TEXT) = ?
		ORDER BY user_id LIMIT 1`, sbAdminStat).Scan(&edit)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("importer: read sb_user: %w", err)
	}
	return edit, true, nil
}

// readSB2AdminEdit returns the `edit` field of the lowest-id
// administrator among data/user/*.cgi. The index file data/user.cgi is
// skipped because it does not carry `edit`.
func readSB2AdminEdit(dir string) (string, bool, error) {
	files, err := os.ReadDir(filepath.Join(dir, "user"))
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("importer: read SB2 user dir: %w", err)
	}
	var edit string
	var bestID int64
	found := false
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".cgi") {
			continue
		}
		rows, err := readSB2Records(filepath.Join(dir, "user", f.Name()))
		if err != nil {
			return "", false, err
		}
		if len(rows) == 0 {
			continue
		}
		r := rows[0]
		// elements: id, wid, name, pass, real, disp, mail, notice, stat,
		// order, prof, aws, edit, ext, …
		if strings.TrimSpace(at(r, 8)) != sbAdminStat {
			continue
		}
		id := atoi64(at(r, 0))
		if found && id >= bestID {
			continue
		}
		bestID, edit, found = id, at(r, 12), true
	}
	return edit, found, nil
}
