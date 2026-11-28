package importer_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/serendipitynz/serenebach/internal/importer"
)

// sbUser is one SB administrator-or-not profile row: only the columns the
// comment-mode import reads.
type sbUser struct {
	id, stat, edit string
}

func weblogCommentMode(t *testing.T, db *sql.DB) string {
	t.Helper()
	var mode string
	if err := db.QueryRow(`SELECT comment_mode FROM weblogs WHERE id = 1`).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	return mode
}

func presetWeblogCommentMode(t *testing.T, db *sql.DB, mode string) {
	t.Helper()
	if _, err := db.Exec(`UPDATE weblogs SET comment_mode = ? WHERE id = 1`, mode); err != nil {
		t.Fatal(err)
	}
}

func addSB3Users(t *testing.T, path string, users []sbUser) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE sb_user (user_id INTEGER PRIMARY KEY NOT NULL, user_wid INTEGER, user_name VARCHAR(32), user_stat INTEGER, user_edit VARCHAR(255))`); err != nil {
		t.Fatal(err)
	}
	for _, u := range users {
		if _, err := db.Exec(`INSERT INTO sb_user (user_id, user_wid, user_name, user_stat, user_edit) VALUES (?, 0, 'u', ?, ?)`,
			u.id, u.stat, u.edit); err != nil {
			t.Fatal(err)
		}
	}
}

func addSB2Users(t *testing.T, dir string, users []sbUser) {
	t.Helper()
	mustMkdir(t, filepath.Join(dir, "user"))
	for _, u := range users {
		// elements: id, wid, name, pass, real, disp, mail, notice, stat,
		// order, prof, aws, edit, ext, …
		mustWrite(t, filepath.Join(dir, "user", u.id+".cgi"),
			sb2Row(u.id, "0", "u", "crypt", "", "0", "", "0", u.stat, u.id, "", "", u.edit, ""),
		)
	}
}

// editWithComment is a SB profile `edit` value whose `comment` option
// (the fourth field) is c; the rest is SB3's DEFAULT_OPTION.
func editWithComment(c string) string {
	return "1:1:0:" + c + ":1:1:0:0:3:10:0:0:0000000001111111111111111111:0:0:0::"
}

var commentModeImportCases = []struct {
	name        string
	preset      string
	users       []sbUser
	want        string
	wantWarning bool
}{
	{"comment 0 closes", "open", []sbUser{{"0", "0", editWithComment("0")}}, "closed", false},
	{"comment 1 opens", "moderated", []sbUser{{"0", "0", editWithComment("1")}}, "open", false},
	{"comment 2 moderates", "open", []sbUser{{"0", "0", editWithComment("2")}}, "moderated", false},
	{
		"lowest admin id wins over later admins and non-admins", "open",
		[]sbUser{
			{"0", "2", editWithComment("0")}, // not an administrator
			{"5", "0", editWithComment("0")},
			{"3", "0", editWithComment("2")},
		},
		"moderated", false,
	},
	{"no administrator leaves the weblog alone", "open", []sbUser{{"0", "1", editWithComment("0")}}, "open", false},
	{"unreadable option leaves the weblog alone", "closed", []sbUser{{"0", "0", "1:1"}}, "closed", true},
	{"unknown option value leaves the weblog alone", "closed", []sbUser{{"0", "0", editWithComment("9")}}, "closed", true},
}

func assertCommentModeImport(t *testing.T, db *sql.DB, report *importer.Report, want string, wantWarning bool) {
	t.Helper()
	if got := weblogCommentMode(t, db); got != want {
		t.Errorf("weblog comment_mode = %q, want %q", got, want)
	}
	warned := false
	for _, w := range report.Warnings {
		if strings.Contains(w, "comment setting") {
			warned = true
		}
	}
	if warned != wantWarning {
		t.Errorf("comment setting warning = %v, want %v (warnings: %v)", warned, wantWarning, report.Warnings)
	}
}

func TestImportSB3AdminCommentDefault(t *testing.T) {
	for _, tc := range commentModeImportCases {
		t.Run(tc.name, func(t *testing.T) {
			src := buildSB3Fixture(t)
			addSB3Users(t, src, tc.users)
			a := destApp(t)
			presetWeblogCommentMode(t, a.DB, tc.preset)
			report, err := importer.Import(context.Background(), a.DB, src, importer.Options{TargetWID: 1, AuthorID: 1})
			if err != nil {
				t.Fatalf("Import: %v", err)
			}
			assertCommentModeImport(t, a.DB, report, tc.want, tc.wantWarning)
		})
	}
}

func TestImportSB3WithoutUserTableKeepsCommentMode(t *testing.T) {
	src := buildSB3Fixture(t)
	a := destApp(t)
	presetWeblogCommentMode(t, a.DB, "open")
	report, err := importer.Import(context.Background(), a.DB, src, importer.Options{TargetWID: 1, AuthorID: 1})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	assertCommentModeImport(t, a.DB, report, "open", false)
}

func TestImportSB2AdminCommentDefault(t *testing.T) {
	for _, tc := range commentModeImportCases {
		t.Run(tc.name, func(t *testing.T) {
			dir := buildSB2Fixture(t)
			addSB2Users(t, dir, tc.users)
			a := destApp(t)
			presetWeblogCommentMode(t, a.DB, tc.preset)
			report, err := importer.Import(context.Background(), a.DB, dir, importer.Options{TargetWID: 1, AuthorID: 1, SBVersion: 2})
			if err != nil {
				t.Fatalf("Import: %v", err)
			}
			assertCommentModeImport(t, a.DB, report, tc.want, tc.wantWarning)
		})
	}
}

func TestImportSB2WithoutUserDirKeepsCommentMode(t *testing.T) {
	dir := buildSB2Fixture(t)
	a := destApp(t)
	presetWeblogCommentMode(t, a.DB, "open")
	report, err := importer.Import(context.Background(), a.DB, dir, importer.Options{TargetWID: 1, AuthorID: 1, SBVersion: 2})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	assertCommentModeImport(t, a.DB, report, "open", false)
}

// entryACMCases pairs a SB acm with the comment mode the imported entry
// must carry when the administrator's profile default is 1 (open).
var entryACMCases = []struct {
	id, acm, want string
}{
	{"300", "1", "default"},   // matches the weblog → follows it
	{"301", "0", "closed"},    // refused in SB
	{"302", "2", "moderated"}, // held for approval in SB
	{"303", "", "closed"},     // Perl reads an empty acm as 0
	{"304", "3", "default"},   // any other number publishes like 1
}

func entryCommentModeByLegacyID(t *testing.T, db *sql.DB, legacyID string) string {
	t.Helper()
	var mode string
	if err := db.QueryRow(`SELECT comment_mode FROM entries WHERE legacy_id = ?`, legacyID).Scan(&mode); err != nil {
		t.Fatalf("entry legacy_id %s: %v", legacyID, err)
	}
	return mode
}

func TestImportSB3EntryACM(t *testing.T) {
	src := buildSB3Fixture(t)
	addSB3Users(t, src, []sbUser{{"0", "0", editWithComment("1")}})
	db, err := sql.Open("sqlite", "file:"+src)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`ALTER TABLE sb_entry ADD COLUMN entry_acm INTEGER`); err != nil {
		t.Fatal(err)
	}
	for _, c := range entryACMCases {
		var acm any = c.acm
		if c.acm == "" {
			acm = nil
		}
		if _, err := db.Exec(`INSERT INTO sb_entry (entry_id, entry_wid, entry_subj, entry_date, entry_stat, entry_body, entry_acm)
			VALUES (?, 0, 'acm', 1700005000, 1, 'b', ?)`, c.id, acm); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()

	a := destApp(t)
	if _, err := importer.Import(context.Background(), a.DB, src, importer.Options{TargetWID: 1, AuthorID: 1}); err != nil {
		t.Fatalf("Import: %v", err)
	}
	for _, c := range entryACMCases {
		if got := entryCommentModeByLegacyID(t, a.DB, c.id); got != c.want {
			t.Errorf("acm %q → %q, want %q", c.acm, got, c.want)
		}
	}
	// Fixture rows written before entry_acm existed read back as NULL.
	if got := entryCommentModeByLegacyID(t, a.DB, "100"); got != "closed" {
		t.Errorf("NULL acm → %q, want closed", got)
	}
}

func TestImportSB3WithoutACMColumnFollowsWeblog(t *testing.T) {
	src := buildSB3Fixture(t)
	addSB3Users(t, src, []sbUser{{"0", "0", editWithComment("0")}})
	a := destApp(t)
	if _, err := importer.Import(context.Background(), a.DB, src, importer.Options{TargetWID: 1, AuthorID: 1}); err != nil {
		t.Fatalf("Import: %v", err)
	}
	if got := entryCommentModeByLegacyID(t, a.DB, "100"); got != "default" {
		t.Errorf("entry without acm column → %q, want default", got)
	}
}

func TestImportSB2EntryACM(t *testing.T) {
	dir := buildSB2Fixture(t)
	addSB2Users(t, dir, []sbUser{{"0", "0", editWithComment("1")}})
	for _, c := range entryACMCases {
		mustWrite(t, filepath.Join(dir, "entry", c.id+".cgi"),
			sb2Row(c.id, "0", "acm", "", "1700005000", "1", "1", "0", "0", "", "+0900", "", "",
				c.acm, "1", "", "", "b", "", "", "", "", ""),
		)
	}
	a := destApp(t)
	if _, err := importer.Import(context.Background(), a.DB, dir, importer.Options{TargetWID: 1, AuthorID: 1, SBVersion: 2}); err != nil {
		t.Fatalf("Import: %v", err)
	}
	for _, c := range entryACMCases {
		if got := entryCommentModeByLegacyID(t, a.DB, c.id); got != c.want {
			t.Errorf("acm %q → %q, want %q", c.acm, got, c.want)
		}
	}
}

// Without an administrator profile the weblog keeps the destination's
// mode (moderated after seed), so acm=1 entries carry an explicit open:
// SB published their comments immediately.
func TestImportSB2EntryACMWithoutProfile(t *testing.T) {
	dir := buildSB2Fixture(t)
	a := destApp(t)
	if _, err := importer.Import(context.Background(), a.DB, dir, importer.Options{TargetWID: 1, AuthorID: 1, SBVersion: 2}); err != nil {
		t.Fatalf("Import: %v", err)
	}
	if got := weblogCommentMode(t, a.DB); got != "moderated" {
		t.Fatalf("weblog comment_mode = %q, want the seeded moderated", got)
	}
	if got := entryCommentModeByLegacyID(t, a.DB, "100"); got != "open" {
		t.Errorf("acm 1 on a moderated weblog → %q, want open", got)
	}
}
