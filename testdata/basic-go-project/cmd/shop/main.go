package main

import (
	"log"
	"net/http"

	"example.com/shop/internal/api"
	"example.com/shop/internal/auth"
	"example.com/shop/internal/store"
)

func main() {
	users := store.NewUserStore()
	svc := auth.NewService(users, auth.NewMemorySessions())
	mux := http.NewServeMux()
	api.Register(mux, api.NewHandler(svc))
	log.Fatal(http.ListenAndServe(":8080", mux))
}
