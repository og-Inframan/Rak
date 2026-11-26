package storefake

import (
	"context"

	"github.com/og-inframan/rak/api/internal/store"
)

// A build's live feed, as store.Postgres keeps it (store.ActivityStore).

var _ store.ActivityStore = (*Store)(nil)

func (s *Store) AddActivity(_ context.Context, buildID string, lines []store.Activity) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("AddActivity"); err != nil {
		return err
	}
	if _, ok := s.builds[buildID]; !ok {
		return store.ErrNotFound
	}
	for _, l := range lines {
		s.seq++
		l.ID, l.BuildID = s.seq, buildID
		if l.At.IsZero() {
			l.At = s.now()
		}
		s.activity = append(s.activity, l)
	}
	// The build's newest store.KeptActivity lines are kept.
	var kept []store.Activity
	n := 0
	for i := len(s.activity) - 1; i >= 0; i-- {
		a := s.activity[i]
		if a.BuildID == buildID {
			if n >= store.KeptActivity {
				continue
			}
			n++
		}
		kept = append(kept, a)
	}
	for i, j := 0, len(kept)-1; i < j; i, j = i+1, j-1 {
		kept[i], kept[j] = kept[j], kept[i]
	}
	s.activity = kept
	return nil
}

func (s *Store) Activity(_ context.Context, buildID string, afterID int64, tail int) ([]store.Activity, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []store.Activity{}
	for _, a := range s.activity {
		if a.BuildID == buildID && a.ID > afterID {
			out = append(out, a)
		}
	}
	if afterID > 0 || tail <= 0 || tail > store.MaxActivity {
		tail = store.MaxActivity
	}
	if afterID <= 0 && len(out) > tail {
		out = out[len(out)-tail:]
	}
	if len(out) > store.MaxActivity {
		out = out[:store.MaxActivity]
	}
	return out, nil
}

func (s *Store) LastActivity(_ context.Context, buildID, runID string) (store.Activity, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.activity) - 1; i >= 0; i-- {
		if a := s.activity[i]; a.BuildID == buildID && a.RunID == runID {
			return a, true, nil
		}
	}
	return store.Activity{}, false, nil
}
