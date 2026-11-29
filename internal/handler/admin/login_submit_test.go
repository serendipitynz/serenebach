package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/serendipitynz/serenebach/internal/domain"
	"github.com/serendipitynz/serenebach/internal/session"
	"github.com/serendipitynz/serenebach/internal/storage"
	"github.com/serendipitynz/serenebach/internal/storage/repo"
	"github.com/serendipitynz/serenebach/internal/storage/sqlite"
)

// raceLoginAttempts is well past loginMaxFailures so that a limiter which
// checks the count before recording lets most of them through.
const raceLoginAttempts = 30

func openRaceStore(t *testing.T, path string) *repo.Store {
	t.Helper()
	db, err := sqlite.Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return repo.New(db)
}

func seedRaceUser(t *testing.T, path string) {
	t.Helper()
	db, err := sqlite.Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	if err := storage.Up(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// A real bcrypt cost keeps the verification slow enough that, without
	// an atomic reservation, every request is still inside it when the
	// others check the count.
	hash, err := bcrypt.GenerateFromPassword([]byte("correct horse"), 10)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.New(db).CreateUser(context.Background(), domain.User{
		WID: 1, Name: "alice", DisplayName: "alice", Email: "alice@example.com", Role: 1,
	}, string(hash)); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
}

// Wrong passwords for one (IP, name) sent all at once must reach the
// password check at most loginMaxFailures times. The persistent server
// shares one connection pool between requests; under CGI each request is
// its own process with its own handle, so both are exercised.
func TestLoginSubmitLimitsConcurrentFailures(t *testing.T) {
	for _, tc := range []struct {
		name             string
		handlePerAttempt bool
	}{
		{"shared pool", false},
		{"handle per request", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "sb.db")
			seedRaceUser(t, path)
			shared := openRaceStore(t, path)

			handlers := make([]*Handler, raceLoginAttempts)
			for i := range handlers {
				store := shared
				if tc.handlePerAttempt {
					store = openRaceStore(t, path)
				}
				handlers[i] = &Handler{Store: store, WID: 1, Sessions: session.NewManager(store)}
			}

			bodies := make([]string, raceLoginAttempts)
			codes := make([]int, raceLoginAttempts)
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i, h := range handlers {
				wg.Add(1)
				go func() {
					defer wg.Done()
					form := url.Values{"name": {"alice"}, "password": {"wrong"}}
					req := httptest.NewRequest(http.MethodPost, "/admin/login", strings.NewReader(form.Encode()))
					req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
					req.Header.Set("Accept-Language", "en")
					req.RemoteAddr = "203.0.113.7:4000"
					rec := httptest.NewRecorder()
					<-start
					h.loginSubmit(rec, req)
					codes[i], bodies[i] = rec.Code, rec.Body.String()
				}()
			}
			close(start)
			wg.Wait()

			verified, blocked := 0, 0
			for i, body := range bodies {
				switch {
				case strings.Contains(body, "Incorrect username or password"):
					verified++
				case strings.Contains(body, "Too many sign-in attempts"):
					blocked++
				default:
					t.Errorf("attempt %d: status %d, body neither rejected nor rate-limited: %.200s", i, codes[i], body)
				}
			}
			if verified != loginMaxFailures || blocked != raceLoginAttempts-loginMaxFailures {
				t.Errorf("verified %d, blocked %d; want %d verified, %d blocked",
					verified, blocked, loginMaxFailures, raceLoginAttempts-loginMaxFailures)
			}
		})
	}
}

// When the attempt cannot be recorded, the password is not checked at all,
// even a correct one: letting it through would reopen the bypass for anyone
// able to make the write fail.
func TestLoginSubmitRefusesWhenAttemptCannotBeRecorded(t *testing.T) {
	h, db := newAdminTestHandler(t)
	h.Sessions = session.NewManager(h.Store)
	hash, err := bcrypt.GenerateFromPassword([]byte("correct horse"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Store.CreateUser(context.Background(), domain.User{
		WID: 1, Name: "alice", DisplayName: "alice", Email: "alice@example.com", Role: 1,
	}, string(hash)); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := db.Exec(`CREATE TRIGGER login_failures_insert_fails BEFORE INSERT ON login_failures
		BEGIN SELECT RAISE(ABORT, 'database is locked'); END`); err != nil {
		t.Fatal(err)
	}

	form := url.Values{"name": {"alice"}, "password": {"correct horse"}}
	req := httptest.NewRequest(http.MethodPost, "/admin/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.loginSubmit(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	if n := countSessions(t, db); n != 0 {
		t.Errorf("sessions rows = %d, want 0 (signed in past an unrecorded attempt)", n)
	}
}
