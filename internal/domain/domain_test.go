package domain

import "testing"

func TestIsValidCanonicalURL(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"https://example.com/post", true},
		{"http://example.com", true},
		{"https://example.com/?a=1&b=2", true},
		{"", false},                  // empty is "no canonical", not a valid URL
		{"/relative/path", false},    // must be absolute
		{"example.com/post", false},  // missing scheme
		{"ftp://example.com", false}, // non-web scheme
		{"javascript:alert(1)", false},
		{"https://", false}, // scheme but no host
	}
	for _, c := range cases {
		if got := IsValidCanonicalURL(c.in); got != c.want {
			t.Errorf("IsValidCanonicalURL(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestEffectiveCommentMode(t *testing.T) {
	weblogModes := []CommentMode{CommentOpen, CommentModerated, CommentClosed}
	for _, w := range weblogModes {
		for _, m := range []CommentMode{CommentDefault, "", "bogus"} {
			if got := (Entry{CommentMode: m}).EffectiveCommentMode(w); got != w {
				t.Errorf("entry %q on weblog %q = %q, want the weblog's mode", m, w, got)
			}
		}
		for _, m := range weblogModes {
			if got := (Entry{CommentMode: m}).EffectiveCommentMode(w); got != m {
				t.Errorf("entry %q on weblog %q = %q, want the entry's mode", m, w, got)
			}
		}
	}
}

// Migration 0055 maps accept_comments 1 → default and 0 → closed. Under
// the old rule a closed weblog won over the flag and a false flag won
// over an open or moderated weblog; the mapped mode must reproduce that
// outcome for every combination.
func TestEntryCommentModeMigrationKeepsOutcome(t *testing.T) {
	migrated := map[bool]CommentMode{true: CommentDefault, false: CommentClosed}
	for _, w := range []CommentMode{CommentOpen, CommentModerated, CommentClosed} {
		for _, accept := range []bool{true, false} {
			old := w
			if w == CommentClosed || !accept {
				old = CommentClosed
			}
			if got := (Entry{CommentMode: migrated[accept]}).EffectiveCommentMode(w); got != old {
				t.Errorf("weblog %q, accept_comments %v: migrated outcome %q, old outcome %q", w, accept, got, old)
			}
		}
	}
}

func TestCommentModeValidForEntry(t *testing.T) {
	for _, m := range []CommentMode{CommentDefault, CommentOpen, CommentModerated, CommentClosed} {
		if !m.ValidForEntry() {
			t.Errorf("%q should be valid for an entry", m)
		}
	}
	if CommentDefault.Valid() {
		t.Errorf("default must not be valid as a weblog mode")
	}
	for _, m := range []CommentMode{"", "bogus"} {
		if m.ValidForEntry() {
			t.Errorf("%q should be invalid for an entry", m)
		}
	}
}
