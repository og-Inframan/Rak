package storefake

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// Notifications (store/notify.go) in memory: subscriptions one by endpoint,
// each moment claimed once, and a project's emails reserved under the lock,
// as the Postgres store's advisory lock does.

var _ store.Notifications = (*Store)(nil)

type notifyFake struct {
	subs     map[string]*store.PushSubscription // by ID
	updated  map[string]int64                   // a subscription's order of saving
	emailOff map[string]bool                    // by user
	presence map[[2]string]store.Presence       // by user and project
	moments  map[int64]*momentFake
	order    int64
}

type momentFake struct {
	m          store.Moment
	leaseUntil time.Time
	created    time.Time
}

// notified is the notifications' state; under the lock.
func (s *Store) notified() *notifyFake {
	if s.notify == nil {
		s.notify = &notifyFake{
			subs: map[string]*store.PushSubscription{}, updated: map[string]int64{}, emailOff: map[string]bool{},
			presence: map[[2]string]store.Presence{}, moments: map[int64]*momentFake{},
		}
	}
	return s.notify
}

func (s *Store) SavePushSubscription(_ context.Context, sub store.PushSubscription) (store.PushSubscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("SavePushSubscription"); err != nil {
		return store.PushSubscription{}, err
	}
	if _, ok := s.users[sub.UserID]; !ok {
		return store.PushSubscription{}, store.ErrNotFound
	}
	if sub.Endpoint == "" || sub.P256DH == "" || sub.Auth == "" {
		return store.PushSubscription{}, errors.New("storefake: a push subscription needs its endpoint and keys")
	}
	n := s.notified()
	n.order++
	for id, have := range n.subs {
		if have.Endpoint == sub.Endpoint {
			have.UserID, have.P256DH, have.Auth, have.UserAgent = sub.UserID, sub.P256DH, sub.Auth, sub.UserAgent
			n.updated[id] = n.order
			s.keepNewestSubs(sub.UserID)
			return *have, nil
		}
	}
	sub.ID, sub.CreatedAt, sub.LastSentAt = newID(), s.now(), nil
	cp := sub
	n.subs[sub.ID] = &cp
	n.updated[sub.ID] = n.order
	s.keepNewestSubs(sub.UserID)
	return sub, nil
}

// keepNewestSubs drops a customer's subscriptions past the newest
// MaxPushSubscriptions; under the lock.
func (s *Store) keepNewestSubs(userID string) {
	n := s.notified()
	mine := s.subsOf(userID)
	for _, sub := range mine[min(len(mine), store.MaxPushSubscriptions):] {
		delete(n.subs, sub.ID)
		delete(n.updated, sub.ID)
	}
}

// subsOf is the customer's subscriptions, newest first; under the lock.
func (s *Store) subsOf(userID string) []store.PushSubscription {
	n := s.notified()
	out := []store.PushSubscription{}
	for _, sub := range n.subs {
		if sub.UserID == userID {
			out = append(out, *sub)
		}
	}
	sort.Slice(out, func(i, j int) bool { return n.updated[out[i].ID] > n.updated[out[j].ID] })
	return out
}

func (s *Store) DeletePushSubscription(_ context.Context, userID, endpoint string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.notified()
	for id, sub := range n.subs {
		if sub.UserID == userID && sub.Endpoint == endpoint {
			delete(n.subs, id)
			delete(n.updated, id)
			return true, nil
		}
	}
	return false, nil
}

func (s *Store) ForgetPushSubscription(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.notified()
	delete(n.subs, id)
	delete(n.updated, id)
	return nil
}

func (s *Store) PushSubscriptionsOf(_ context.Context, userID string) ([]store.PushSubscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.subsOf(userID), nil
}

func (s *Store) PushSent(_ context.Context, id string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sub, ok := s.notified().subs[id]; ok {
		t := at
		sub.LastSentAt = &t
	}
	return nil
}

func (s *Store) EmailNotices(_ context.Context, userID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[userID]; !ok {
		return false, store.ErrNotFound
	}
	return !s.notified().emailOff[userID], nil
}

func (s *Store) SetEmailNotices(_ context.Context, userID string, on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("SetEmailNotices"); err != nil {
		return err
	}
	if _, ok := s.users[userID]; !ok {
		return store.ErrNotFound
	}
	s.notified().emailOff[userID] = !on
	return nil
}

func (s *Store) SeenProject(_ context.Context, userID, projectID string, visible bool, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.projects[projectID]; !ok {
		return store.ErrNotFound
	}
	n := s.notified()
	key := [2]string{userID, projectID}
	p := n.presence[key]
	t := at
	if visible {
		if p.VisibleAt == nil || t.After(*p.VisibleAt) {
			p.VisibleAt = &t
		}
	} else if p.HiddenAt == nil || t.After(*p.HiddenAt) {
		p.HiddenAt = &t
	}
	n.presence[key] = p
	return nil
}

func (s *Store) PresenceOf(_ context.Context, userID, projectID string) (store.Presence, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.notified().presence[[2]string{userID, projectID}], nil
}

func (s *Store) MomentSources(_ context.Context, since time.Time, limit int) ([]store.MomentSource, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 {
		limit = 100
	}
	n := s.notified()
	out := []store.MomentSource{}
	for i, m := range s.messages {
		if m.Role != store.RoleAssistant || !m.CreatedAt.After(since) {
			continue
		}
		if _, taken := n.moments[m.ID]; taken {
			continue
		}
		p, ok := s.projects[m.ProjectID]
		if !ok {
			continue
		}
		src := store.MomentSource{MessageID: m.ID, ProjectID: m.ProjectID, UserID: p.UserID, Kind: m.Kind, Text: m.Text, At: m.CreatedAt}
		switch m.Kind {
		case store.KindNotice:
			src.Data = m.Data
		case store.KindText:
			// The turn: the messages after the customer's last before it.
			var cards []store.MessageKind
			for j := i - 1; j >= 0; j-- {
				c := s.messages[j]
				if c.ProjectID != m.ProjectID {
					continue
				}
				if c.Role == store.RoleUser {
					break
				}
				if c.Role == store.RoleAssistant && (c.Kind == store.KindQuestions || c.Kind == store.KindPalettes || c.Kind == store.KindDesign) {
					cards = append([]store.MessageKind{c.Kind}, cards...)
				}
			}
			if len(cards) == 0 {
				continue
			}
			src.Cards = cards
		default:
			continue
		}
		out = append(out, src)
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

func (s *Store) ClaimMoment(_ context.Context, m store.Moment) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("ClaimMoment"); err != nil {
		return false, err
	}
	n := s.notified()
	if _, taken := n.moments[m.MessageID]; taken {
		return false, nil
	}
	if m.EmailState == "" {
		m.EmailState = store.EmailNone
	}
	n.order++
	n.moments[m.MessageID] = &momentFake{m: m, created: s.now()}
	return true, nil
}

func (s *Store) SetMomentPush(_ context.Context, messageID int64, pushed int, note string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if mf, ok := s.notified().moments[messageID]; ok {
		mf.m.Pushed, mf.m.PushNote = max(pushed, 0), note
	}
	return nil
}

func (s *Store) PushedSince(_ context.Context, projectID string, since time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	for _, mf := range s.notified().moments {
		if mf.m.ProjectID == projectID && mf.m.Pushed > 0 && mf.created.After(since) {
			count++
		}
	}
	return count, nil
}

func (s *Store) ClaimDueEmails(_ context.Context, now time.Time, lease time.Duration, limit int) ([]store.Moment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 {
		limit = 20
	}
	var due []*momentFake
	for _, mf := range s.notified().moments {
		m := mf.m
		if (m.EmailState == store.EmailDue && m.EmailDueAt != nil && !m.EmailDueAt.After(now)) ||
			(m.EmailState == store.EmailSending && mf.leaseUntil.Before(now)) {
			due = append(due, mf)
		}
	}
	sort.Slice(due, func(i, j int) bool { return due[i].m.MessageID < due[j].m.MessageID })
	out := []store.Moment{}
	for _, mf := range due[:min(len(due), limit)] {
		mf.m.EmailState, mf.leaseUntil = store.EmailSending, now.Add(lease)
		out = append(out, mf.m)
	}
	return out, nil
}

func (s *Store) ReserveEmail(_ context.Context, messageID int64, projectID string, max int, window time.Duration, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sent := 0
	n := s.notified()
	for _, mf := range n.moments {
		if mf.m.ProjectID == projectID && mf.m.EmailState == store.EmailSent && mf.m.EmailSentAt != nil && mf.m.EmailSentAt.After(now.Add(-window)) {
			sent++
		}
	}
	mf, ok := n.moments[messageID]
	if !ok || mf.m.EmailState != store.EmailSending {
		return false, nil
	}
	if sent >= max {
		mf.m.EmailState, mf.m.EmailNote = store.EmailSkipped, "throttled"
		return false, nil
	}
	t := now
	mf.m.EmailState, mf.m.EmailSentAt = store.EmailSent, &t
	mf.m.EmailAttempts++
	return true, nil
}

func (s *Store) SetMomentEmail(_ context.Context, messageID int64, state store.EmailState, note string, at *time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("SetMomentEmail"); err != nil {
		return err
	}
	mf, ok := s.notified().moments[messageID]
	if !ok {
		return nil
	}
	switch state {
	case store.EmailSkipped, store.EmailFailed:
		mf.m.EmailState, mf.m.EmailNote = state, note
	case store.EmailDue:
		if at == nil {
			return errors.New("storefake: an email due needs when")
		}
		t := *at
		mf.m.EmailState, mf.m.EmailDueAt, mf.m.EmailNote = store.EmailDue, &t, note
	default:
		return errors.New("storefake: a moment's email is set due, skipped or failed")
	}
	return nil
}

// Moment is a moment as kept: what a test reads.
func (s *Store) Moment(messageID int64) (store.Moment, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	mf, ok := s.notified().moments[messageID]
	if !ok {
		return store.Moment{}, false
	}
	return mf.m, true
}

// Moments is every moment kept, in the order of their messages: what a test
// reads.
func (s *Store) Moments() []store.Moment {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []store.Moment{}
	for _, mf := range s.notified().moments {
		out = append(out, mf.m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].MessageID < out[j].MessageID })
	return out
}
