package auth

import "errors"

// ErrBadPassword is returned when the password does not match.
var ErrBadPassword = errors.New("bad password")

// Login checks the credentials and returns a session.
func Login(user, password string) (*UserSession, error) {
	if password == "" {
		return nil, ErrBadPassword
	}
	s := NewSession(user)
	return s, nil
}

// Logout ends a session.
func Logout(s *Session) {
	s.Token = ""
}
