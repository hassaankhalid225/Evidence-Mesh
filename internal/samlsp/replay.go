package samlsp

import (
	"sync"
	"time"
)

// MaxReplayEntries caps the replay cache. When it is full of unexpired IDs, a new assertion is
// refused (as a replay would be) rather than an old ID forgotten early: forgetting would reopen
// the replay window for that ID.
const MaxReplayEntries = 100000

// ReplayCache remembers the IDs of assertions already used to sign in, each until it could no
// longer be accepted anyway (profiles §4.1.4.5). It is in memory, one process, like the sessions
// (ADR-0010 §7): a restart forgets it, and a restart also ends every pending sign-in, whose
// request IDs an old assertion would have to match. It is safe for concurrent use.
type ReplayCache struct {
	mu   sync.Mutex
	seen map[string]time.Time // assertion ID → remember until
}

// NewReplayCache returns an empty cache.
func NewReplayCache() *ReplayCache { return &ReplayCache{seen: map[string]time.Time{}} }

// Use records id as used until the given time and reports whether it was unused. Expired entries
// are purged when the cache is full.
func (c *ReplayCache) Use(id string, until, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if t, ok := c.seen[id]; ok && now.Before(t) {
		return false
	}
	if len(c.seen) >= MaxReplayEntries {
		for k, t := range c.seen {
			if !now.Before(t) {
				delete(c.seen, k)
			}
		}
		if len(c.seen) >= MaxReplayEntries {
			return false
		}
	}
	c.seen[id] = until
	return true
}

// Len returns the number of remembered IDs (expired ones included until purged).
func (c *ReplayCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.seen)
}
