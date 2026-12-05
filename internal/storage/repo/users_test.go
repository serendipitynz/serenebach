package repo

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/serendipitynz/serenebach/internal/domain"
)

func TestUserCRUD(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	// CreateUser
	id, err := s.CreateUser(ctx, domain.User{
		WID:         1,
		Name:        "testuser",
		DisplayName: "Test User",
		Email:       "test@example.com",
		Role:        domain.RoleRegular,
		Description: "Hello world",
		SortOrder:   1,
	}, "hashed-password")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if id == 0 {
		t.Fatal("expected non-zero id")
	}

	// UserByID
	u, err := s.UserByID(ctx, id)
	if err != nil {
		t.Fatalf("UserByID: %v", err)
	}
	if u.Name != "testuser" {
		t.Errorf("name = %q, want testuser", u.Name)
	}
	if u.DisplayName != "Test User" {
		t.Errorf("display_name = %q, want Test User", u.DisplayName)
	}
	if u.Role != domain.RoleRegular {
		t.Errorf("role = %d, want %d", u.Role, domain.RoleRegular)
	}
	if u.Description != "Hello world" {
		t.Errorf("description = %q, want Hello world", u.Description)
	}

	// UpdateUser
	u.DisplayName = "Test User Updated"
	u.Role = domain.RolePower
	u.Description = "Updated bio"
	if err := s.UpdateUser(ctx, *u); err != nil {
		t.Fatalf("UpdateUser: %v", err)
	}
	updated, err := s.UserByID(ctx, id)
	if err != nil {
		t.Fatalf("UserByID after update: %v", err)
	}
	if updated.DisplayName != "Test User Updated" {
		t.Errorf("display_name after update = %q, want Test User Updated", updated.DisplayName)
	}
	if updated.Role != domain.RolePower {
		t.Errorf("role after update = %d, want %d", updated.Role, domain.RolePower)
	}
	if updated.Description != "Updated bio" {
		t.Errorf("description after update = %q, want Updated bio", updated.Description)
	}

	// DeleteUser
	if err := s.DeleteUser(ctx, 1, id); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}
	_, err = s.UserByID(ctx, id)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestUserNameUnique(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	_, err := s.CreateUser(ctx, domain.User{
		WID: 1, Name: "dupname", DisplayName: "A", Email: "a@a.com",
		Role: domain.RoleRegular,
	}, "hash1")
	if err != nil {
		t.Fatalf("first CreateUser: %v", err)
	}

	_, err = s.CreateUser(ctx, domain.User{
		WID: 1, Name: "dupname", DisplayName: "B", Email: "b@b.com",
		Role: domain.RoleRegular,
	}, "hash2")
	if !errors.Is(err, ErrUserNameInUse) {
		t.Errorf("expected ErrUserNameInUse, got %v", err)
	}
}

func TestUserUpdateNameUnique(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	id1, _ := s.CreateUser(ctx, domain.User{
		WID: 1, Name: "user_a", DisplayName: "A", Email: "a@a.com",
		Role: domain.RoleRegular,
	}, "hash")
	id2, _ := s.CreateUser(ctx, domain.User{
		WID: 1, Name: "user_b", DisplayName: "B", Email: "b@b.com",
		Role: domain.RoleRegular,
	}, "hash")

	_ = id1
	_ = id2

	err := s.UpdateUser(ctx, domain.User{
		ID: id2, WID: 1, Name: "user_a", DisplayName: "B", Email: "b@b.com",
		Role: domain.RoleRegular,
	})
	if !errors.Is(err, ErrUserNameInUse) {
		t.Errorf("expected ErrUserNameInUse on update, got %v", err)
	}
}

func TestUserOrdering(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	ids := make([]int64, 3)
	for i, name := range []string{"user_c", "user_a", "user_b"} {
		id, err := s.CreateUser(ctx, domain.User{
			WID: 1, Name: name, DisplayName: name, Email: name + "@test.com",
			Role: domain.RoleRegular, SortOrder: i,
		}, "hash")
		if err != nil {
			t.Fatalf("CreateUser %q: %v", name, err)
		}
		ids[i] = id
	}

	all, err := s.ListUsers(ctx, 1)
	if err != nil {
		t.Fatalf("ListUsers: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("len = %d, want 3", len(all))
	}
	// Should be ordered by sort_order, then id
	if all[0].SortOrder != 0 || all[1].SortOrder != 1 || all[2].SortOrder != 2 {
		t.Errorf("sort order: %d %d %d, want 0 1 2",
			all[0].SortOrder, all[1].SortOrder, all[2].SortOrder)
	}

	// Reorder
	if err := s.ReorderUsers(ctx, 1, []int64{ids[2], ids[1], ids[0]}); err != nil {
		t.Fatalf("ReorderUsers: %v", err)
	}
	reordered, _ := s.ListUsers(ctx, 1)
	if reordered[0].ID != ids[2] || reordered[1].ID != ids[1] || reordered[2].ID != ids[0] {
		t.Errorf("reorder failed: %d %d %d, want %d %d %d",
			reordered[0].ID, reordered[1].ID, reordered[2].ID, ids[2], ids[1], ids[0])
	}
}

func TestVisibleProfileUsersFilter(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	_, err := s.CreateUser(ctx, domain.User{
		WID: 1, Name: "visible_user", DisplayName: "V", Email: "v@v.com",
		Role: domain.RoleRegular, ListVisible: true, SortOrder: 1,
	}, "hash")
	if err != nil {
		t.Fatalf("CreateUser visible: %v", err)
	}
	_, err = s.CreateUser(ctx, domain.User{
		WID: 1, Name: "hidden_user", DisplayName: "H", Email: "h@h.com",
		Role: domain.RoleRegular, ListVisible: false, SortOrder: 2,
	}, "hash")
	if err != nil {
		t.Fatalf("CreateUser hidden: %v", err)
	}

	all, _ := s.ListUsers(ctx, 1)
	if len(all) != 2 {
		t.Fatalf("ListUsers len = %d, want 2", len(all))
	}

	visible, err := s.VisibleProfileUsers(ctx, 1)
	if err != nil {
		t.Fatalf("VisibleProfileUsers: %v", err)
	}
	if len(visible) != 1 {
		t.Fatalf("VisibleProfileUsers len = %d, want 1", len(visible))
	}
	if visible[0].Name != "visible_user" {
		t.Errorf("visible name = %q, want visible_user", visible[0].Name)
	}
}

func TestUserWIDScoping(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	id1, _ := s.CreateUser(ctx, domain.User{
		WID: 1, Name: "wid1_user", DisplayName: "U1", Email: "u1@u.com",
		Role: domain.RoleRegular,
	}, "hash")
	id2, _ := s.CreateUser(ctx, domain.User{
		WID: 2, Name: "wid2_user", DisplayName: "U2", Email: "u2@u.com",
		Role: domain.RoleRegular,
	}, "hash")

	_ = id1
	_ = id2

	// ListUsers should be scoped by WID
	all1, _ := s.ListUsers(ctx, 1)
	if len(all1) != 1 || all1[0].Name != "wid1_user" {
		t.Errorf("ListUsers wid=1 invalid")
	}
	all2, _ := s.ListUsers(ctx, 2)
	if len(all2) != 1 || all2[0].Name != "wid2_user" {
		t.Errorf("ListUsers wid=2 invalid")
	}
}

func TestUserNotFoundErrors(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	_, err := s.UserByID(ctx, 9999)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound for UserByID, got %v", err)
	}

	err = s.UpdateUser(ctx, domain.User{
		ID: 9999, Name: "x", DisplayName: "X", Email: "x@x.com",
		Role: domain.RoleRegular,
	})
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound for UpdateUser, got %v", err)
	}

	err = s.UpdateUserAIConfig(ctx, 9999, domain.User{})
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound for UpdateUserAIConfig, got %v", err)
	}

	err = s.UpdateUserPassword(ctx, 9999, "hash", nil)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound for UpdateUserPassword, got %v", err)
	}

	err = s.DeleteUser(ctx, 1, 9999)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound for DeleteUser, got %v", err)
	}
}

func TestUserAIConfig(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	id, _ := s.CreateUser(ctx, domain.User{
		WID: 1, Name: "ai_user", DisplayName: "AI", Email: "ai@ai.com",
		Role: domain.RoleRegular,
	}, "hash")

	err := s.UpdateUserAIConfig(ctx, id, domain.User{
		AIKind:           "openai-compat",
		AIBaseURL:        "http://localhost:1234/v1",
		AIModel:          "qwen2-5",
		AIAPIKeyEnc:      "encrypted-key",
		AIAutoAlt:        true,
		AITimeoutSeconds: 120,
	})
	if err != nil {
		t.Fatalf("UpdateUserAIConfig: %v", err)
	}

	u, _ := s.UserByID(ctx, id)
	if u.AIKind != "openai-compat" {
		t.Errorf("ai_kind = %q, want openai-compat", u.AIKind)
	}
	if u.AIBaseURL != "http://localhost:1234/v1" {
		t.Errorf("ai_base_url = %q", u.AIBaseURL)
	}
	if u.AIModel != "qwen2-5" {
		t.Errorf("ai_model = %q", u.AIModel)
	}
	if u.AIAPIKeyEnc != "encrypted-key" {
		t.Errorf("ai_api_key_enc = %q", u.AIAPIKeyEnc)
	}
	if !u.AIAutoAlt {
		t.Error("expected ai_auto_alt = true")
	}
	if u.AITimeoutSeconds != 120 {
		t.Errorf("ai_timeout_seconds = %d, want 120", u.AITimeoutSeconds)
	}

	// Clear AI config
	err = s.UpdateUserAIConfig(ctx, id, domain.User{
		AIKind: "", // Empty means disabled
	})
	if err != nil {
		t.Fatalf("UpdateUserAIConfig clear: %v", err)
	}
	cleared, _ := s.UserByID(ctx, id)
	if cleared.AIKind != "" {
		t.Errorf("ai_kind after clear = %q, want empty", cleared.AIKind)
	}
}

func TestUserPassword(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	id, _ := s.CreateUser(ctx, domain.User{
		WID: 1, Name: "pw_user", DisplayName: "PW", Email: "pw@pw.com",
		Role: domain.RoleRegular,
	}, "initial-hash")

	err := s.UpdateUserPassword(ctx, id, "new-hash", nil)
	if err != nil {
		t.Fatalf("UpdateUserPassword: %v", err)
	}
	// Success: no error. The hash is verified via UserByName in integration tests.
}

func TestHasAdminUserAndCountAdmins(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	// No admin user yet
	has, err := s.HasAdminUser(ctx)
	if err != nil {
		t.Fatalf("HasAdminUser: %v", err)
	}
	if has {
		t.Error("expected HasAdminUser = false with no admin")
	}

	count, err := s.CountAdmins(ctx, 1)
	if err != nil {
		t.Fatalf("CountAdmins empty: %v", err)
	}
	if count != 0 {
		t.Errorf("CountAdmins = %d, want 0", count)
	}

	// Create an admin
	_, err = s.CreateUser(ctx, domain.User{
		WID: 1, Name: "admin_user", DisplayName: "Admin", Email: "admin@admin.com",
		Role: domain.RoleAdmin, SortOrder: 1,
	}, "hash")
	if err != nil {
		t.Fatalf("CreateUser admin: %v", err)
	}

	has, err = s.HasAdminUser(ctx)
	if err != nil {
		t.Fatalf("HasAdminUser: %v", err)
	}
	if !has {
		t.Error("expected HasAdminUser = true after creating admin")
	}

	count, err = s.CountAdmins(ctx, 1)
	if err != nil {
		t.Fatalf("CountAdmins: %v", err)
	}
	if count != 1 {
		t.Errorf("CountAdmins = %d, want 1", count)
	}
}

func TestUserDeleteClearsSessions(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	id, _ := s.CreateUser(ctx, domain.User{
		WID: 1, Name: "del_user", DisplayName: "DU", Email: "du@du.com",
		Role: domain.RoleRegular,
	}, "hash")

	// Create a session
	err := s.CreateSession(ctx, "session-token-123", id, time.Now().Add(24*time.Hour).Unix())
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// Verify session exists
	u, err := s.SessionUser(ctx, "session-token-123")
	if err != nil {
		t.Fatalf("SessionUser before delete: %v", err)
	}
	if u.ID != id {
		t.Errorf("session user id = %d, want %d", u.ID, id)
	}

	// Delete the user
	if err := s.DeleteUser(ctx, 1, id); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}

	// Session should also be gone
	_, err = s.SessionUser(ctx, "session-token-123")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound for session after user delete, got %v", err)
	}
}

func TestUserListVisibleDefault(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	id, err := s.CreateUser(ctx, domain.User{
		WID: 1, Name: "default_vis", DisplayName: "DV", Email: "dv@dv.com",
		Role: domain.RoleRegular,
	}, "hash")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	u, _ := s.UserByID(ctx, id)
	if u.ListVisible {
		t.Error("expected ListVisible = false by default")
	}

	// Toggle list_visible on
	u.ListVisible = true
	if err := s.UpdateUser(ctx, *u); err != nil {
		t.Fatalf("UpdateUser: %v", err)
	}
	updated, _ := s.UserByID(ctx, id)
	if !updated.ListVisible {
		t.Error("expected ListVisible = true after update")
	}

	// VisibleProfileUsers should now include this user
	visible, _ := s.VisibleProfileUsers(ctx, 1)
	if len(visible) != 1 || visible[0].ID != id {
		t.Errorf("VisibleProfileUsers should contain the user")
	}
}

func sessionCount(t *testing.T, s *Store, userID int64) int {
	t.Helper()
	var n int
	if err := s.db.QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM sessions WHERE user_id = ?`, userID).Scan(&n); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	return n
}

func passwordHash(t *testing.T, s *Store, userID int64) string {
	t.Helper()
	var h string
	if err := s.db.QueryRowContext(context.Background(),
		`SELECT password_hash FROM users WHERE id = ?`, userID).Scan(&h); err != nil {
		t.Fatalf("read password_hash: %v", err)
	}
	return h
}

func TestUpdateUserPasswordRevokesThatUsersSessions(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	exp := time.Now().Add(time.Hour).Unix()

	alice, _ := s.CreateUser(ctx, domain.User{WID: 1, Name: "alice", DisplayName: "A", Email: "a@a.com", Role: domain.RoleRegular}, "old")
	bob, _ := s.CreateUser(ctx, domain.User{WID: 1, Name: "bob", DisplayName: "B", Email: "b@b.com", Role: domain.RoleRegular}, "old")
	for _, tok := range []string{"alice-1", "alice-2"} {
		if err := s.CreateSession(ctx, tok, alice, exp); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateSession(ctx, "bob-1", bob, exp); err != nil {
		t.Fatal(err)
	}

	if err := s.UpdateUserPassword(ctx, alice, "new", nil); err != nil {
		t.Fatalf("UpdateUserPassword: %v", err)
	}
	if n := sessionCount(t, s, alice); n != 0 {
		t.Errorf("alice sessions = %d, want 0", n)
	}
	if _, err := s.SessionUser(ctx, "bob-1"); err != nil {
		t.Errorf("bob's session should survive alice's change: %v", err)
	}

	if err := s.UpdateUserPassword(ctx, bob, "new", &ReplacementSession{Token: "bob-2", ExpiresAt: exp}); err != nil {
		t.Fatalf("UpdateUserPassword with replacement: %v", err)
	}
	if _, err := s.SessionUser(ctx, "bob-1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob-1 after change: err = %v, want ErrNotFound", err)
	}
	if u, err := s.SessionUser(ctx, "bob-2"); err != nil || u.ID != bob {
		t.Errorf("replacement session = %v, %v; want bob", u, err)
	}
}

// A failure after the password write must roll the write back: a new
// password with the old sessions intact is exactly the state the revocation
// exists to prevent.
func TestUpdateUserPasswordRollsBackWhenSessionsFail(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	exp := time.Now().Add(time.Hour).Unix()

	alice, _ := s.CreateUser(ctx, domain.User{WID: 1, Name: "alice", DisplayName: "A", Email: "a@a.com", Role: domain.RoleRegular}, "old")
	bob, _ := s.CreateUser(ctx, domain.User{WID: 1, Name: "bob", DisplayName: "B", Email: "b@b.com", Role: domain.RoleRegular}, "old")
	if err := s.CreateSession(ctx, "alice-1", alice, exp); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSession(ctx, "taken", bob, exp); err != nil {
		t.Fatal(err)
	}

	// The replacement collides with bob's token, so its INSERT fails after
	// the password UPDATE and the session DELETE have both run.
	err := s.UpdateUserPassword(ctx, alice, "new", &ReplacementSession{Token: "taken", ExpiresAt: exp})
	if err == nil {
		t.Fatal("UpdateUserPassword succeeded despite the token collision")
	}
	if h := passwordHash(t, s, alice); h != "old" {
		t.Errorf("password_hash = %q, want the old hash kept", h)
	}
	if n := sessionCount(t, s, alice); n != 1 {
		t.Errorf("alice sessions = %d, want 1 (delete rolled back)", n)
	}
}

func TestUpdateUserProfileLeavesRoleAndSortOrder(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	id, err := s.CreateUser(ctx, domain.User{
		WID: 1, Name: "author", DisplayName: "Author", Email: "a@example.com",
		Role: domain.RolePower, SortOrder: 4,
	}, "hash")
	if err != nil {
		t.Fatal(err)
	}
	stale, err := s.UserByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	// An admin demotes and reorders the user after the profile save has
	// read its row but before it writes.
	demoted := *stale
	demoted.Role = domain.RoleRegular
	demoted.SortOrder = 9
	if err := s.UpdateUser(ctx, demoted); err != nil {
		t.Fatal(err)
	}

	stale.DisplayName = "Renamed"
	stale.Description = "bio"
	if err := s.UpdateUserProfile(ctx, *stale); err != nil {
		t.Fatal(err)
	}

	got, err := s.UserByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Role != domain.RoleRegular || got.SortOrder != 9 {
		t.Errorf("role/sort_order = %d/%d, want %d/9 kept from the admin edit", got.Role, got.SortOrder, domain.RoleRegular)
	}
	if got.DisplayName != "Renamed" || got.Description != "bio" {
		t.Errorf("profile fields = %q/%q, want the profile save's values", got.DisplayName, got.Description)
	}
}
