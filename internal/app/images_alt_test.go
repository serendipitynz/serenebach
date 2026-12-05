package app_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/serendipitynz/serenebach/internal/app"
)

// fakeOpenAIServer stands up a tiny HTTP endpoint speaking the
// OpenAI chat-completions shape. Tests point the ai config at its
// URL so we can exercise the admin alt-generation handler without
// requiring a live LM Studio instance in CI.
func fakeOpenAIServer(t *testing.T, reply string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !bytes.Contains(body, []byte(`"type":"image_url"`)) {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":{"message":"vision part missing"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"choices":[{"message":{"role":"assistant","content":"` + reply + `"}}],
			"usage":{"prompt_tokens":12,"completion_tokens":5,"total_tokens":17}
		}`))
	}))
}

func TestImagesGenerateAltEndToEnd(t *testing.T) {
	t.Setenv("SB_AI_SECRET", "test-secret-images-alt")

	a := newTestApp(t)
	cookies := login(t, a.Handler(), "admin", "changeme")

	fake := fakeOpenAIServer(t, "A red square on a blank background.")
	defer fake.Close()

	configureFakeAutoAltAI(t, a, cookies, fake.URL)
	id := uploadProbeImage(t, a, cookies)
	assertProbeImageStored(t, a, id)
	assertAltGenerationResponse(t, a, cookies, id)
	assertAltGenerationPersisted(t, a, id)
}

// configureFakeAutoAltAI flips the signed-in user's AI config to the
// fake OpenAI-compat server with auto-alt turned on so the upload
// handler triggers the alt request flow.
func configureFakeAutoAltAI(t *testing.T, a *app.App, cookies []*http.Cookie, baseURL string) {
	t.Helper()
	_ = authedPOSTForm(t, a.Handler(), "/admin/settings/ai", url.Values{
		"ai_enabled":  {"on"},
		"ai_kind":     {"openai-compat"},
		"ai_base_url": {baseURL},
		"ai_model":    {"fake-vision"},
		"ai_auto_alt": {"on"},
	}, cookies)
}

// uploadProbeImage builds an 8×8 red PNG, posts it through the admin
// upload endpoint, and returns the new image's id. A real PNG is
// required so the upload handler's image.Decode succeeds and the
// stored file shows up on disk for the alt reader.
func uploadProbeImage(t *testing.T, a *app.App, cookies []*http.Cookie) int64 {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for x := 0; x < 8; x++ {
		for y := 0; y < 8; y++ {
			img.Set(x, y, color.RGBA{R: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode: %v", err)
	}

	w := postUpload(t, a.Handler(), cookies, "probe.png", buf.Bytes(), true)
	if w.Code != 201 {
		t.Fatalf("upload = %d, body=%s", w.Code, w.Body.String())
	}
	var upload map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &upload); err != nil {
		t.Fatalf("decode upload: %v", err)
	}
	id := int64(upload["id"].(float64))
	if id == 0 {
		t.Fatalf("upload returned no id")
	}
	if got, _ := upload["auto_alt_requested"].(bool); !got {
		t.Fatalf("expected auto_alt_requested=true after enabling auto-alt")
	}
	return id
}

func assertProbeImageStored(t *testing.T, a *app.App, id int64) {
	t.Helper()
	var stored string
	_ = a.DB.QueryRow(`SELECT stored_path FROM images WHERE id = ?`, id).Scan(&stored)
	if stored == "" {
		t.Fatalf("stored_path blank for id=%d", id)
	}
	if _, err := os.Stat(filepath.Join(a.Config.ImageDir, filepath.FromSlash(stored))); err != nil {
		t.Fatalf("stored file missing: %v", err)
	}
}

func assertAltGenerationResponse(t *testing.T, a *app.App, cookies []*http.Cookie, id int64) {
	t.Helper()
	w := authedPOSTForm(t, a.Handler(), "/admin/images/"+strconv.FormatInt(id, 10)+"/alt", url.Values{}, cookies)
	if w.Code != 200 {
		t.Fatalf("alt endpoint = %d, body=%s", w.Code, w.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if ok, _ := resp["ok"].(bool); !ok {
		t.Fatalf("response !ok: %v", resp)
	}
	if got, _ := resp["alt"].(string); !strings.Contains(got, "red square") {
		t.Errorf("alt = %q, want fake-reply text", got)
	}
}

func assertAltGenerationPersisted(t *testing.T, a *app.App, id int64) {
	t.Helper()
	var savedAlt string
	_ = a.DB.QueryRow(`SELECT alt_text FROM images WHERE id = ?`, id).Scan(&savedAlt)
	if !strings.Contains(savedAlt, "red square") {
		t.Errorf("saved alt_text = %q", savedAlt)
	}
	var auditCount int
	_ = a.DB.QueryRow(`SELECT COUNT(*) FROM mcp_audit_log WHERE tool = 'ai.alt_generate'`).Scan(&auditCount)
	if auditCount != 1 {
		t.Errorf("ai.alt_generate audit count = %d, want 1", auditCount)
	}
}

// TestImagesUploadFlagsAutoAltWhenEnabled confirms the upload JSON
// returns auto_alt_requested = true for users who opted into auto
// alt, and false when the user hasn't configured an AI provider.
func TestImagesUploadFlagsAutoAltWhenEnabled(t *testing.T) {
	t.Setenv("SB_AI_SECRET", "test-secret-upload-flag")

	a := newTestApp(t)
	cookies := login(t, a.Handler(), "admin", "changeme")

	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.White)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode: %v", err)
	}

	// Step 1: no AI configured. auto_alt_requested should be false.
	w := postUpload(t, a.Handler(), cookies, "pre.png", buf.Bytes(), true)
	if w.Code != 201 {
		t.Fatalf("pre upload = %d", w.Code)
	}
	var pre map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &pre)
	if got, _ := pre["auto_alt_requested"].(bool); got {
		t.Errorf("auto_alt_requested = true without AI config")
	}

	// Step 2: configure AI + autoAlt, upload again.
	fake := fakeOpenAIServer(t, "x")
	defer fake.Close()
	_ = authedPOSTForm(t, a.Handler(), "/admin/settings/ai", url.Values{
		"ai_enabled":  {"on"},
		"ai_kind":     {"openai-compat"},
		"ai_base_url": {fake.URL},
		"ai_model":    {"fake-vision"},
		"ai_auto_alt": {"on"},
	}, cookies)

	w = postUpload(t, a.Handler(), cookies, "post.png", buf.Bytes(), true)
	if w.Code != 201 {
		t.Fatalf("post upload = %d", w.Code)
	}
	var post map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &post)
	if got, _ := post["auto_alt_requested"].(bool); !got {
		t.Errorf("auto_alt_requested should be true after enabling auto-alt")
	}
}

// TestImagesGenerateAltOwnerRule holds alt generation to the rename /
// delete owner rule: a regular author is refused on someone else's image
// before the file is read or any AI endpoint is called, while their own
// images and power / admin users are unaffected.
//
// Non-admin AI traffic may only reach public addresses, so the loopback
// fake answers only the admin. Whether a non-admin request got past the
// owner check is read from the audit log instead: every call that reaches
// the provider writes an ai.alt_generate row, success or failure.
func TestImagesGenerateAltOwnerRule(t *testing.T) {
	t.Setenv("SB_AI_SECRET", "test-secret-images-alt-owner")

	a := newTestApp(t)
	adminCookies := login(t, a.Handler(), "admin", "changeme")
	createAltTestUser(t, a, adminCookies, "alice", "3")
	createAltTestUser(t, a, adminCookies, "bob", "2")
	aliceCookies := login(t, a.Handler(), "alice", "pa55word")
	bobCookies := login(t, a.Handler(), "bob", "pa55word")

	fake := fakeOpenAIServer(t, "A red square on a blank background.")
	defer fake.Close()
	for _, c := range [][]*http.Cookie{adminCookies, aliceCookies, bobCookies} {
		configureFakeAutoAltAI(t, a, c, fake.URL)
	}

	adminImage := uploadProbeImage(t, a, adminCookies)
	aliceImage := uploadProbeImage(t, a, aliceCookies)
	if _, err := a.DB.Exec(`UPDATE images SET alt_text = 'kept' WHERE id = ?`, adminImage); err != nil {
		t.Fatal(err)
	}

	generate := func(cookies []*http.Cookie, id int64) int {
		t.Helper()
		return authedPOSTForm(t, a.Handler(), "/admin/images/"+strconv.FormatInt(id, 10)+"/alt", url.Values{}, cookies).Code
	}
	auditRows := func() int {
		t.Helper()
		var n int
		if err := a.DB.QueryRow(`SELECT COUNT(*) FROM mcp_audit_log WHERE tool = 'ai.alt_generate'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	before := auditRows()
	if code := generate(aliceCookies, adminImage); code != http.StatusForbidden {
		t.Errorf("regular on another user's image = %d, want 403", code)
	}
	if got := auditRows(); got != before {
		t.Errorf("refused request reached the provider: audit rows %d -> %d", before, got)
	}
	var alt string
	if err := a.DB.QueryRow(`SELECT alt_text FROM images WHERE id = ?`, adminImage).Scan(&alt); err != nil {
		t.Fatal(err)
	}
	if alt != "kept" {
		t.Errorf("alt_text after refused request = %q, want unchanged", alt)
	}

	for _, tc := range []struct {
		who     string
		cookies []*http.Cookie
		id      int64
	}{
		{"regular on own image", aliceCookies, aliceImage},
		{"power on another user's image", bobCookies, adminImage},
		{"admin on another user's image", adminCookies, aliceImage},
	} {
		before := auditRows()
		if code := generate(tc.cookies, tc.id); code != http.StatusOK {
			t.Errorf("%s = %d, want 200", tc.who, code)
		}
		if got := auditRows(); got != before+1 {
			t.Errorf("%s did not reach the provider: audit rows %d -> %d", tc.who, before, got)
		}
	}
	if err := a.DB.QueryRow(`SELECT alt_text FROM images WHERE id = ?`, aliceImage).Scan(&alt); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(alt, "red square") {
		t.Errorf("admin-generated alt_text = %q, want the fake reply", alt)
	}
}

func createAltTestUser(t *testing.T, a *app.App, adminCookies []*http.Cookie, name, role string) {
	t.Helper()
	w := authedPOSTForm(t, a.Handler(), "/admin/users/new", url.Values{
		"name":             {name},
		"display_name":     {name},
		"password":         {"pa55word"},
		"password_confirm": {"pa55word"},
		"email":            {name + "@example.com"},
		"role":             {role},
	}, adminCookies)
	if w.Code != http.StatusFound {
		t.Fatalf("create %s = %d, body:\n%s", name, w.Code, w.Body.String())
	}
}
