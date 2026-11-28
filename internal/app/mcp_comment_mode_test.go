package app_test

import (
	"strings"
	"testing"
)

func TestMCPEntryCommentMode(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	cookies := login(t, a.Handler(), "admin", "changeme")
	token, _ := issueMCPTokenWithScope(t, a, cookies, "comment-mode-probe", "write")

	created := parseEntryJSON(t, toolCallResult(t, callTool(t, a.Handler(), token, "create_entry", map[string]any{
		"title": "comment mode",
		"body":  "x",
	})))
	if created.CommentMode != "default" {
		t.Errorf("create without comment_mode = %q, want default", created.CommentMode)
	}
	if got := entryCommentMode(t, a.DB, created.ID); got != "default" {
		t.Errorf("stored comment_mode = %q, want default", got)
	}

	steps := []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"comment_mode": "open"}, "open"},
		{map[string]any{"title": "renamed"}, "open"}, // omitted → unchanged
		{map[string]any{"accept_comments": false}, "closed"},
		{map[string]any{"accept_comments": true}, "default"},
		{map[string]any{"comment_mode": "moderated", "accept_comments": false}, "moderated"},
	}
	for _, st := range steps {
		args := map[string]any{"id": created.ID}
		for k, v := range st.args {
			args[k] = v
		}
		got := parseEntryJSON(t, toolCallResult(t, callTool(t, a.Handler(), token, "update_entry", args)))
		if got.CommentMode != st.want {
			t.Errorf("update_entry %v → comment_mode %q, want %q", st.args, got.CommentMode, st.want)
		}
	}

	env := callTool(t, a.Handler(), token, "get_entry", map[string]any{"id": created.ID})
	if got := parseEntryJSON(t, toolCallResult(t, env)); got.CommentMode != "moderated" {
		t.Errorf("get_entry comment_mode = %q, want moderated", got.CommentMode)
	}

	closed := parseEntryJSON(t, toolCallResult(t, callTool(t, a.Handler(), token, "create_entry", map[string]any{
		"title":           "closed via legacy flag",
		"body":            "x",
		"accept_comments": false,
	})))
	if closed.CommentMode != "closed" {
		t.Errorf("create with accept_comments=false = %q, want closed", closed.CommentMode)
	}

	env = callTool(t, a.Handler(), token, "create_entry", map[string]any{
		"title":        "bad mode",
		"body":         "x",
		"comment_mode": "sometimes",
	})
	if msg := toolCallErrorText(env); !strings.Contains(msg, "invalid comment_mode") {
		t.Errorf("expected invalid comment_mode error, got %q", msg)
	}
}
