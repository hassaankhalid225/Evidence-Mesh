package queue_test

import (
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/queue"
	"github.com/hassaankhalid225/evidence-mesh/internal/queue/queuetest"
)

// TestMemoryConformance runs the shared queue conformance suite against the in-memory queue.
// internal/queue/pgqueue runs the same suite against PostgreSQL.
func TestMemoryConformance(t *testing.T) {
	queuetest.Run(t, func(_ *testing.T, b queue.Backoff) queuetest.Queue { return queue.NewMemory(b) })
}

// A queue restored from a snapshot must behave exactly like a fresh one.
func TestRestoredMemoryConformance(t *testing.T) {
	queuetest.Run(t, func(t *testing.T, b queue.Backoff) queuetest.Queue {
		q, err := queue.Restore(queue.NewMemory(b).Snapshot(), b)
		if err != nil {
			t.Fatal(err)
		}
		return q
	})
}
