package store

import "errors"

// User is a shop customer.
type User struct {
	ID       int
	Email    string
	password string
}

// CheckPassword compares the stored password.
func (u *User) CheckPassword(p string) bool { return u.password == p }

// UserStore keeps users in memory.
type UserStore struct {
	byEmail map[string]*User
}

// NewUserStore returns a store with one demo user.
func NewUserStore() *UserStore {
	return &UserStore{byEmail: map[string]*User{"demo@example.com": {ID: 1, Email: "demo@example.com", password: "demo-pass"}}}
}

// FindByEmail looks a user up.
func (s *UserStore) FindByEmail(email string) (*User, error) {
	if u, ok := s.byEmail[email]; ok {
		return u, nil
	}
	return nil, errors.New("user not found")
}
