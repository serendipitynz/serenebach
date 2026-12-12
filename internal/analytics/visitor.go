package analytics

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// visitorIDLen is the length of a NewVisitorID value: 16 bytes in unpadded
// base64url.
const visitorIDLen = 22

// returnedCacheLimit bounds the in-process set; past it the set starts
// over, which costs at most one extra upsert per visitor.
const returnedCacheLimit = 50000

// validVisitorID accepts only values in NewVisitorID's format, so a client
// cannot plant arbitrary strings through the cookie. It does not prove the
// server issued the value.
func validVisitorID(id string) bool {
	if len(id) != visitorIDLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		ok := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_'
		if !ok {
			return false
		}
	}
	return true
}

// returnedCache remembers which visitors were already marked today, so a
// long-running server writes once per visitor per day rather than on every
// asset request. Under CGI each process starts empty and every request
// carrying the cookie writes, which the upsert makes harmless.
type returnedCache struct {
	mu  sync.Mutex
	day string
	ids map[string]struct{}
}

// claim reports whether id still needs writing today, and records it.
func (c *returnedCache) claim(id, day string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.day != day || c.ids == nil || len(c.ids) >= returnedCacheLimit {
		c.day = day
		c.ids = map[string]struct{}{}
	}
	if _, ok := c.ids[id]; ok {
		return false
	}
	c.ids[id] = struct{}{}
	return true
}

func (c *returnedCache) forget(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.ids, id)
}

// MarkReturned records that the visitor's cookie came back on a request.
// Any request counts, not just a recorded pageview: a reader who opens one
// page and leaves still sends the cookie back when the browser fetches the
// page's stylesheet, which a cookie-less crawler never does.
func (s *Store) MarkReturned(ctx context.Context, visitorID string) error {
	if s == nil || s.db == nil || !validVisitorID(visitorID) {
		return nil
	}
	now := time.Now()
	if !s.returned.claim(visitorID, dayKey(now, s.location())) {
		return nil
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO analytics_returned_visitors (visitor_id, seen_at) VALUES (?, ?)
		ON CONFLICT(visitor_id) DO UPDATE SET seen_at = excluded.seen_at`,
		visitorID, now.Unix()); err != nil {
		s.returned.forget(visitorID)
		return fmt.Errorf("analytics: mark returned: %w", err)
	}
	return nil
}
