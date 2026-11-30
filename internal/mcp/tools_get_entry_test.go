package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/serendipitynz/serenebach/internal/domain"
)

type getEntryFixture struct {
	srv           *Server
	draftID       int64
	closedID      int64
	publishedID   int64
	hiddenCatID   int64
	numericSlugID int64
}

// newGetEntryFixture seeds one entry per status, a published entry in a
// hidden category, and a published entry whose slug is the draft's id
// so the numeric-slug fallback can be exercised. Every entry belongs to
// author 2 so none of them is the calling token's own (author 1).
func newGetEntryFixture(t *testing.T) getEntryFixture {
	t.Helper()
	srv := newTestServer(t)
	ctx := context.Background()
	create := func(e domain.Entry) int64 {
		t.Helper()
		e.WID = srv.WID
		e.AuthorID = 2
		e.Format = "html"
		e.Body = e.Title + " body"
		e.PostedAt = time.Now()
		id, err := srv.Store.CreateEntry(ctx, e)
		if err != nil {
			t.Fatalf("CreateEntry(%q): %v", e.Title, err)
		}
		return id
	}
	hiddenCat, err := srv.Store.CreateCategory(ctx, domain.Category{WID: srv.WID, Name: "Hidden", Slug: "hidden", Hidden: true}, 0)
	if err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}
	f := getEntryFixture{srv: srv}
	f.draftID = create(domain.Entry{Title: "Draft", Slug: "draft-entry", Status: domain.EntryDraft})
	f.closedID = create(domain.Entry{Title: "Closed", Slug: "closed-entry", Status: domain.EntryClosed})
	f.publishedID = create(domain.Entry{Title: "Published", Slug: "published-entry", Status: domain.EntryPublished})
	f.hiddenCatID = create(domain.Entry{Title: "In hidden category", Slug: "hidden-cat-entry", Status: domain.EntryPublished, CategoryID: hiddenCat})
	f.numericSlugID = create(domain.Entry{Title: "Numeric slug", Slug: strconv.FormatInt(f.draftID, 10), Status: domain.EntryPublished})
	return f
}

func getEntryArgs(t *testing.T, args map[string]any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}
	return b
}

func getEntryResult(t *testing.T, out string) (id int64, status string) {
	t.Helper()
	var got struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("decode get_entry output %q: %v", out, err)
	}
	return got.ID, got.Status
}

func TestGetEntryReadScopeHidesUnpublished(t *testing.T) {
	f := newGetEntryFixture(t)
	ctx := WithAuth(context.Background(), domain.MCPScopeRead, 1, 1)
	cases := []struct {
		name string
		args map[string]any
	}{
		{"draft by id", map[string]any{"id": f.draftID}},
		{"draft by slug", map[string]any{"slug": "draft-entry"}},
		{"closed by id", map[string]any{"id": f.closedID}},
		{"closed by slug", map[string]any{"slug": "closed-entry"}},
		{"closed by numeric slug", map[string]any{"slug": strconv.FormatInt(f.closedID, 10)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := f.srv.callTool(ctx, "get_entry", getEntryArgs(t, tc.args))
			if err == nil {
				t.Fatalf("expected entry not found, got %s", out)
			}
			if err.Error() != "entry not found" {
				t.Errorf("err = %q, want %q", err, "entry not found")
			}
		})
	}
}

func TestGetEntryReadScopeReturnsPublished(t *testing.T) {
	f := newGetEntryFixture(t)
	ctx := WithAuth(context.Background(), domain.MCPScopeRead, 1, 1)
	cases := []struct {
		name   string
		args   map[string]any
		wantID int64
	}{
		{"published by id", map[string]any{"id": f.publishedID}, f.publishedID},
		{"published by slug", map[string]any{"slug": "published-entry"}, f.publishedID},
		// A hidden category only drops entries from listings; the
		// permalink stays public, so read scope may fetch it too.
		{"hidden category by id", map[string]any{"id": f.hiddenCatID}, f.hiddenCatID},
		{"hidden category by slug", map[string]any{"slug": "hidden-cat-entry"}, f.hiddenCatID},
		// The id behind this numeric slug is a draft, so the lookup must
		// fall through to the published entry that owns the slug.
		{"numeric slug shadowed by a draft id", map[string]any{"slug": strconv.FormatInt(f.draftID, 10)}, f.numericSlugID},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := f.srv.callTool(ctx, "get_entry", getEntryArgs(t, tc.args))
			if err != nil {
				t.Fatalf("get_entry: %v", err)
			}
			if id, status := getEntryResult(t, out); id != tc.wantID || status != "published" {
				t.Errorf("got id=%d status=%q, want id=%d status=published", id, status, tc.wantID)
			}
		})
	}
}

func TestGetEntryWriteScopeReadsUnpublished(t *testing.T) {
	f := newGetEntryFixture(t)
	ctx := WithAuth(context.Background(), domain.MCPScopeWrite, 1, 1)
	cases := []struct {
		name       string
		args       map[string]any
		wantID     int64
		wantStatus string
	}{
		{"draft by id", map[string]any{"id": f.draftID}, f.draftID, "draft"},
		{"draft by slug", map[string]any{"slug": "draft-entry"}, f.draftID, "draft"},
		{"draft by numeric slug", map[string]any{"slug": strconv.FormatInt(f.draftID, 10)}, f.draftID, "draft"},
		{"closed by id", map[string]any{"id": f.closedID}, f.closedID, "closed"},
		{"closed by slug", map[string]any{"slug": "closed-entry"}, f.closedID, "closed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := f.srv.callTool(ctx, "get_entry", getEntryArgs(t, tc.args))
			if err != nil {
				t.Fatalf("get_entry: %v", err)
			}
			if id, status := getEntryResult(t, out); id != tc.wantID || status != tc.wantStatus {
				t.Errorf("got id=%d status=%q, want id=%d status=%q", id, status, tc.wantID, tc.wantStatus)
			}
		})
	}
}

// Serve is the stdio entry point; it grants write scope itself, so the
// caller's context carries no auth here.
func TestGetEntryStdioReadsDrafts(t *testing.T) {
	f := newGetEntryFixture(t)
	req, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{
			"name":      "get_entry",
			"arguments": map[string]any{"id": f.draftID},
		},
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	var out bytes.Buffer
	f.srv.In = strings.NewReader(string(req) + "\n")
	f.srv.Out = &out
	if err := f.srv.Serve(context.Background()); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	var resp struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("decode response %q: %v", out.String(), err)
	}
	if resp.Result.IsError || len(resp.Result.Content) != 1 {
		t.Fatalf("stdio get_entry failed: %s", out.String())
	}
	if id, status := getEntryResult(t, resp.Result.Content[0].Text); id != f.draftID || status != "draft" {
		t.Errorf("got id=%d status=%q, want id=%d status=draft", id, status, f.draftID)
	}
}
