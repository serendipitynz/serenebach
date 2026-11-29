package admin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log"
	"net/http"
	"time"
)

// loginRateLimit enforces a sliding-window failure counter on the
// admin login endpoint. Keyed by (client_ip, username) so a hostile
// user can't lock out an existing admin by hammering their username
// from a different IP, and a single IP can't spray-hammer distinct
// usernames to learn valid ones.
//
// Settings are tuned for a self-hosted admin panel: 5 failures / 15
// minutes / per (ip, user) is tight enough to make brute-force
// impractical (≤ 480 attempts/day against any single account even
// from a large proxy pool, much less if the attacker is pinned to a
// single IP) while still letting a genuine user fat-finger their
// password a few times without getting locked out.
const (
	loginMaxFailures  = 5
	loginWindowPeriod = 15 * time.Minute
)

// loginFailureStore is the slice of repo.Store the limiter needs.
type loginFailureStore interface {
	ReserveLoginAttempt(ctx context.Context, key string, at, since int64, limit int) (bool, int64, error)
	ClearLoginFailures(ctx context.Context, key string) error
}

// loginLimiter keeps its failures in the database rather than in memory:
// under CGI every request is a new process, so an in-memory counter
// restarted from zero on each attempt and limited nothing. A single path
// keeps the persistent server and CGI behaving alike (the counter also
// survives a restart).
//
// An attempt is recorded before the password is checked, not after: a
// count read before the check and a failure written after it leave the
// whole bcrypt run between them, and every request sent inside that gap
// saw room under the limit. The recorded attempt is the failure; a
// successful login clears the key.
type loginLimiter struct {
	store loginFailureStore
	clock func() time.Time
}

func newLoginLimiter(store loginFailureStore) *loginLimiter {
	return &loginLimiter{store: store, clock: time.Now}
}

// reserve records an attempt for (ip, user) and reports whether the
// password may be checked. When it may not, retry is how long until the
// oldest counted attempt leaves the window. Callers run it BEFORE
// verifying the password and call recordSuccess when the check passes.
//
// A store error is returned rather than treated as permission, so the
// caller refuses the login. Sessions live in the same database, so a store
// that cannot take this write cannot sign anyone in either; letting the
// attempt through would only hand the bypass back to whoever can make the
// write fail, for instance by piling on concurrent requests.
func (l *loginLimiter) reserve(ctx context.Context, ip, user string) (ok bool, retry time.Duration, err error) {
	now := l.clock()
	reserved, oldest, err := l.store.ReserveLoginAttempt(ctx, limitKey(ip, user), now.Unix(), now.Add(-loginWindowPeriod).Unix(), loginMaxFailures)
	if err != nil {
		return false, 0, err
	}
	if reserved {
		return true, 0, nil
	}
	retry = time.Unix(oldest, 0).Add(loginWindowPeriod).Sub(now)
	if retry < 0 {
		retry = 0
	}
	return false, retry, nil
}

// loginRecordTimeout bounds recordSuccess's write, which runs detached
// from the request's cancellation.
const loginRecordTimeout = 5 * time.Second

func (l *loginLimiter) recordSuccess(ctx context.Context, ip, user string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), loginRecordTimeout)
	defer cancel()
	if err := l.store.ClearLoginFailures(ctx, limitKey(ip, user)); err != nil {
		log.Printf("admin.loginLimiter: clear: %v", err)
	}
}

// limitKey is stored, so it is hashed: the submitted name can be a
// password typed into the wrong field. The NUL separator keeps
// ("1.2.3.4", "x|y") and ("1.2.3.4|x", "y") apart.
func limitKey(ip, user string) string {
	sum := sha256.Sum256([]byte(ip + "\x00" + user))
	return hex.EncodeToString(sum[:])
}

// loginRemoteIP resolves the rate-limit IP key through the handler's
// trusted-proxy list. Forwarded headers are honoured only when the
// immediate peer is on the configured proxy CIDR; everyone else gets
// RemoteAddr so a brute-forcer cannot rotate the per-(ip,user) bucket
// by spraying X-Forwarded-For values.
func (h *Handler) loginRemoteIP(r *http.Request) string {
	return h.TrustedProxies.From(r)
}
