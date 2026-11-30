package auth

// Session is an authenticated session.
type Session struct {
	Token string
	User  string
}

// NewSession creates a session for user.
func NewSession(user string) *Session {
	return &Session{Token: "t-" + user, User: user}
}
