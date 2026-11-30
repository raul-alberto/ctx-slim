package auth

import (
	"errors"
	"sync"
	"time"
)

// ErrSessionStore is returned when a session cannot be persisted.
var ErrSessionStore = errors.New("session store unavailable")

// Session is an authenticated user session.
type Session struct {
	Token     string
	UserID    int
	ExpiresAt time.Time
}

// SessionStore persists sessions.
type SessionStore interface {
	Save(s *Session) error
	Get(token string) (*Session, error)
}

type memorySessions struct {
	mu   sync.Mutex
	data map[string]*Session
}

// NewMemorySessions returns an in-memory SessionStore.
func NewMemorySessions() SessionStore {
	return &memorySessions{}
}

func (m *memorySessions) Save(s *Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[s.Token] = s // data is nil: panics on first save
	return nil
}

func (m *memorySessions) Get(token string) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.data[token], nil
}
