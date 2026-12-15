package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/watch"
)

// watchPoller runs the change watcher from `emctl schedule` (docs/architecture/CHANGE_WATCHER.md
// §7): after a job, when the last poll is at least interval old, every source is polled once.
// The time of the last poll is kept in <dir>/poll.json so a restart does not poll again early.
// Failures are printed and retried at the next opportunity; they never stop test collection.
type watchPoller struct {
	sources  []watch.Source
	w        *watch.Watcher
	interval time.Duration
	out      io.Writer
}

const fileWatchPoll = "poll.json"

type watchPollState struct {
	LastPoll string `json:"lastPoll"`
}

func newWatchPoller(sourcesPath, dir string, interval time.Duration, out io.Writer) (*watchPoller, error) {
	if interval <= 0 {
		return nil, errors.New("--watch-interval must be positive")
	}
	srcs, err := watch.LoadSources(sourcesPath)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &watchPoller{sources: srcs, interval: interval, out: out,
		w: &watch.Watcher{Dir: dir, Fetcher: watch.HTTPFetcher{}, Backfill: 30 * 24 * time.Hour}}, nil
}

func (p *watchPoller) lastPoll() (time.Time, error) {
	b, err := os.ReadFile(filepath.Join(p.w.Dir, fileWatchPoll)) // #nosec G304 -- our own state directory
	if errors.Is(err, os.ErrNotExist) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	var st watchPollState
	if err := json.Unmarshal(b, &st); err != nil {
		return time.Time{}, fmt.Errorf("%s: %w", fileWatchPoll, err)
	}
	return time.Parse(time.RFC3339, st.LastPoll)
}

// maybePoll polls when due and prints one summary line. It reports whether it polled.
func (p *watchPoller) maybePoll(ctx context.Context, now time.Time) bool {
	last, err := p.lastPoll()
	if err != nil {
		fmt.Fprintf(p.out, "watch    state unreadable, polling: %v\n", err)
	} else if !last.IsZero() && now.Sub(last) < p.interval {
		return false
	}
	res, err := p.w.Poll(ctx, p.sources, now)
	if err != nil {
		fmt.Fprintf(p.out, "watch    poll failed (will retry): %v\n", err)
		return true
	}
	fresh, cands, failed := 0, 0, 0
	for _, r := range res {
		fresh += r.New
		cands += r.Candidates
		if r.Err != "" {
			failed++
			fmt.Fprintf(p.out, "watch    %s FAILED: %s\n", r.Source, r.Err)
		}
	}
	fmt.Fprintf(p.out, "watch    %d source(s): %d new change(s), %d drift candidate(s), %d failed\n", len(res), fresh, cands, failed)
	b, _ := json.Marshal(watchPollState{LastPoll: now.UTC().Format(time.RFC3339)})
	if err := os.WriteFile(filepath.Join(p.w.Dir, fileWatchPoll), b, 0o600); err != nil {
		fmt.Fprintf(p.out, "watch    could not save %s: %v\n", fileWatchPoll, err)
	}
	return true
}
