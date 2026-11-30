package api

import "net/http"

// Register wires all HTTP routes onto mux.
func Register(mux *http.ServeMux, h *Handler) {
	mux.HandleFunc("POST /login", h.Login)
	mux.HandleFunc("GET /orders", h.ListOrders)
	http.HandleFunc("/health", Health)
}
