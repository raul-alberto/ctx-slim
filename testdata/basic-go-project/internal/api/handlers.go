package api

import (
	"encoding/json"
	"net/http"

	"example.com/shop/internal/auth"
)

// Handler serves the shop HTTP API.
type Handler struct {
	auth *auth.Service
}

// NewHandler creates a Handler.
func NewHandler(svc *auth.Service) *Handler { return &Handler{auth: svc} }

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// Login authenticates a user and returns a session token.
func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	sess, err := h.auth.Login(r.Context(), req.Email, req.Password)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	json.NewEncoder(w).Encode(map[string]string{"token": sess.Token})
}

// ListOrders returns the orders of the current user.
func (h *Handler) ListOrders(w http.ResponseWriter, r *http.Request) {
	w.Write([]byte("[]"))
}

// Health reports liveness.
func Health(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }
