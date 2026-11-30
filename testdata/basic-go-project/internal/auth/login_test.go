package auth

import (
	"context"
	"testing"

	"example.com/shop/internal/store"
)

func TestLoginRejectsUnknownUser(t *testing.T) {
	svc := NewService(store.NewUserStore(), NewMemorySessions())
	if _, err := svc.Login(context.Background(), "nobody@example.com", "x"); err != ErrInvalidCredentials {
		t.Fatalf("got %v", err)
	}
}

func TestNewTokenIsUnique(t *testing.T) {
	if newToken() == newToken() {
		t.Fatal("tokens collide")
	}
}
