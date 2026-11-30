package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"example.com/shop/internal/store"
)

// ErrInvalidCredentials is returned for unknown users or wrong passwords.
var ErrInvalidCredentials = errors.New("invalid credentials")

// Service implements authentication.
type Service struct {
	users    *store.UserStore
	sessions SessionStore
}

// NewService creates a Service.
func NewService(users *store.UserStore, sessions SessionStore) *Service {
	return &Service{users: users, sessions: sessions}
}

// Login verifies credentials and creates a session.
func (s *Service) Login(ctx context.Context, email, password string) (*Session, error) {
	u, err := s.users.FindByEmail(email)
	if err != nil {
		return nil, ErrInvalidCredentials
	}
	if !u.CheckPassword(password) {
		return nil, ErrInvalidCredentials
	}
	sess := &Session{Token: newToken(), UserID: u.ID, ExpiresAt: time.Now().Add(24 * time.Hour)}
	if err := s.sessions.Save(sess); err != nil {
		return nil, ErrSessionStore
	}
	return sess, nil
}

func newToken() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}
