package storefake

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/og-inframan/rak/api/internal/store"
)

// Notices (store/notice.go): kept once by their key, as the Postgres store's
// unique index keeps them.

func (s *Store) MessagesAfter(_ context.Context, projectID string, afterID int64, kind store.MessageKind) ([]store.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []store.Message{}
	for _, m := range s.messages {
		if m.ProjectID != projectID || m.ID <= afterID || (kind != "" && m.Kind != kind) {
			continue
		}
		out = append(out, withoutHTML(m))
		if len(out) == store.MaxMessagesAfter {
			break
		}
	}
	return out, nil
}

func (s *Store) AddNotice(_ context.Context, n store.Notice) (store.Message, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("AddNotice"); err != nil {
		return store.Message{}, false, err
	}
	if _, ok := s.projects[n.Message.ProjectID]; !ok {
		return store.Message{}, false, store.ErrNotFound
	}
	return s.keepNotice(n)
}

func (s *Store) FinishBuildAndNotify(ctx context.Context, finished store.Build, next store.Build, notice store.NoticeFunc) (store.Build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("FinishBuildAndNotify"); err != nil {
		return store.Build{}, err
	}
	return s.finishBuild(ctx, finished, next, notice)
}

// keepNoticeOf keeps the notice a build ends with, worked out from the build
// made after it; under the lock.
func (s *Store) keepNoticeOf(projectID string, made store.Build, notice store.NoticeFunc) error {
	if notice == nil {
		return nil
	}
	var change *store.ChangeRequest
	if made.Kind == store.BuildChange || made.ChangeRun() {
		if c, ok := s.changes[made.ChangeID]; ok {
			cc := *c
			change = &cc
		}
	}
	n := notice(made, change)
	if n == nil {
		return nil
	}
	switch n.Message.ProjectID {
	case "":
		n.Message.ProjectID = projectID
	case projectID:
	default:
		return fmt.Errorf("storefake: a build's notice is of another project")
	}
	_, _, err := s.keepNotice(*n)
	return err
}

// keepNotice keeps n where its key is not kept yet, else returns the message
// that is; under the lock.
func (s *Store) keepNotice(n store.Notice) (store.Message, bool, error) {
	n.Key = strings.TrimSpace(n.Key)
	if n.Key == "" || len(n.Key) > store.MaxNoticeKey {
		return store.Message{}, false, fmt.Errorf("storefake: a notice's key is 1 to %d characters", store.MaxNoticeKey)
	}
	m := n.Message
	if m.Kind == "" {
		m.Kind = store.KindNotice
	}
	if m.Role == "" {
		m.Role = store.RoleAssistant
	}
	var card store.NoticeCard
	if m.Kind != store.KindNotice || m.Role != store.RoleAssistant || json.Unmarshal(m.Data, &card) != nil {
		return store.Message{}, false, fmt.Errorf("storefake: a notice is the assistant's message of kind notice, with its card")
	}
	key := [2]string{m.ProjectID, n.Key}
	if id, ok := s.noticeKeys[key]; ok {
		kept, _ := s.message(m.ProjectID, id)
		return kept, false, nil
	}
	s.seq++
	m.ID, m.CreatedAt = s.seq, s.now()
	s.messages = append(s.messages, m)
	if s.noticeKeys == nil {
		s.noticeKeys = map[[2]string]int64{}
	}
	s.noticeKeys[key] = m.ID
	return m, true, nil
}

// Notices is the project's notices, oldest first: what a test reads.
func (s *Store) Notices(projectID string) []store.Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []store.Message
	for _, m := range s.messages {
		if m.ProjectID == projectID && m.Kind == store.KindNotice {
			out = append(out, m)
		}
	}
	return out
}
