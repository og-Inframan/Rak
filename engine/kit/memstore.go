package kit

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// MemStore is the kit's users and sessions in memory: for tests, and for an
// engine run with no DATABASE_URL. It behaves as PGStore does.
type MemStore struct {
	mu       sync.Mutex
	users    []*User
	google   map[string]string // google_sub -> user id
	sessions map[string]memSession
}

type memSession struct {
	userID  string
	expires time.Time
}

// NewMemStore is an empty store.
func NewMemStore() *MemStore {
	return &MemStore{google: map[string]string{}, sessions: map[string]memSession{}}
}

// Migrate is Store.Migrate (nothing to make).
func (s *MemStore) Migrate(context.Context) error { return nil }

func (s *MemStore) byID(id string) *User {
	for _, u := range s.users {
		if u.ID == id {
			return u
		}
	}
	return nil
}

func (s *MemStore) by(match func(*User) bool) *User {
	for _, u := range s.users {
		if match(u) {
			return u
		}
	}
	return nil
}

func (s *MemStore) add(u User) User {
	u.ID = newUUID()
	s.users = append(s.users, &u)
	return u
}

// SignInGoogle is Store.SignInGoogle.
func (s *MemStore) SignInGoogle(_ context.Context, current *User, g GoogleIdentity) (User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	email := ""
	if g.EmailVerified {
		email = strings.ToLower(strings.TrimSpace(g.Email))
	}
	name, picture := strings.TrimSpace(g.Name), strings.TrimSpace(g.Picture)
	var u *User
	if id, ok := s.google[g.Sub]; ok {
		u = s.byID(id)
	}
	if u == nil && email != "" {
		u = s.by(func(x *User) bool { return x.Email == email })
	}
	if u == nil && current != nil {
		if c := s.byID(current.ID); c != nil && !s.hasGoogle(c.ID) {
			u = c
		}
	}
	if u == nil {
		nu := s.add(User{Name: name, Email: email, Picture: picture})
		s.google[g.Sub] = nu.ID
		return nu, nil
	}
	for sub, id := range s.google {
		if id == u.ID {
			delete(s.google, sub)
		}
	}
	s.google[g.Sub] = u.ID
	if u.Name == "" {
		u.Name = name
	}
	if u.Picture == "" {
		u.Picture = picture
	}
	if u.Email == "" && email != "" && s.by(func(x *User) bool { return x.Email == email }) == nil {
		u.Email = email
	}
	return *u, nil
}

func (s *MemStore) hasGoogle(id string) bool {
	for _, uid := range s.google {
		if uid == id {
			return true
		}
	}
	return false
}

// SignInPhone is Store.SignInPhone.
func (s *MemStore) SignInPhone(_ context.Context, current *User, phone string) (User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u := s.by(func(x *User) bool { return x.Phone == phone }); u != nil {
		return *u, nil
	}
	if current != nil {
		if c := s.byID(current.ID); c != nil && c.Phone == "" {
			c.Phone = phone
			return *c, nil
		}
	}
	return s.add(User{Phone: phone}), nil
}

// TestUser is Store.TestUser.
func (s *MemStore) TestUser(_ context.Context, name, email, phone string) (User, error) {
	if email == "" && phone == "" {
		return User{}, errors.New("kit: a test's person needs an email or a phone")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if email != "" {
		if u := s.by(func(x *User) bool { return x.Email == email }); u != nil {
			return *u, nil
		}
	}
	if phone != "" {
		if u := s.by(func(x *User) bool { return x.Phone == phone }); u != nil {
			return *u, nil
		}
	}
	return s.add(User{Name: name, Email: email, Phone: phone}), nil
}

// ImportUser is Store.ImportUser.
func (s *MemStore) ImportUser(_ context.Context, name, email, phone string) (User, bool, error) {
	if email == "" && phone == "" {
		return User{}, false, errors.New("kit: an imported person needs an email or a phone")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var u *User
	if email != "" {
		u = s.by(func(x *User) bool { return x.Email == email })
	}
	if u == nil && phone != "" {
		u = s.by(func(x *User) bool { return x.Phone == phone })
	}
	if u == nil {
		return s.add(User{Name: name, Email: email, Phone: phone}), true, nil
	}
	if u.Name == "" {
		u.Name = name
	}
	if u.Email == "" && email != "" && s.by(func(x *User) bool { return x.Email == email }) == nil {
		u.Email = email
	}
	if u.Phone == "" && phone != "" && s.by(func(x *User) bool { return x.Phone == phone }) == nil {
		u.Phone = phone
	}
	return *u, false, nil
}

// NewSession is Store.NewSession.
func (s *MemStore) NewSession(_ context.Context, userID string, hash []byte, expires, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for h, ss := range s.sessions {
		if ss.expires.Before(now) {
			delete(s.sessions, h)
		}
	}
	if s.byID(userID) == nil {
		return fmt.Errorf("kit: no user %s", userID)
	}
	if _, ok := s.sessions[string(hash)]; ok {
		return errors.New("kit: a session of that token is there already")
	}
	s.sessions[string(hash)] = memSession{userID: userID, expires: expires}
	return nil
}

// UserOfSession is Store.UserOfSession.
func (s *MemStore) UserOfSession(_ context.Context, hash []byte, now time.Time) (User, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ss, ok := s.sessions[string(hash)]
	if !ok || !ss.expires.After(now) {
		return User{}, false, nil
	}
	u := s.byID(ss.userID)
	if u == nil {
		return User{}, false, nil
	}
	return *u, true, nil
}

// EndSession is Store.EndSession.
func (s *MemStore) EndSession(_ context.Context, hash []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, string(hash))
	return nil
}

// Sessions is how many sessions the store keeps (tests).
func (s *MemStore) Sessions() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

// Users is every user (tests).
func (s *MemStore) Users() []User {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]User, len(s.users))
	for i, u := range s.users {
		out[i] = *u
	}
	return out
}

// newUUID is a random (v4) uuid, as Postgres's gen_random_uuid.
func newUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("kit: no randomness: " + err.Error())
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
