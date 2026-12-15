// Command server runs the chat API, WebSocket endpoint and (optionally) the built web client.
package main

import (
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/madelinben/messenger-chat-app/server/internal/auth"
	"github.com/madelinben/messenger-chat-app/server/internal/httpapi"
	"github.com/madelinben/messenger-chat-app/server/internal/hub"
	"github.com/madelinben/messenger-chat-app/server/internal/store"
)

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	secret := os.Getenv("JWT_SECRET")
	tokens, err := auth.NewTokens([]byte(secret), 7*24*time.Hour)
	if err != nil {
		log.Fatalf("set JWT_SECRET to at least 32 random characters (openssl rand -base64 32): %v", err)
	}
	st, err := store.Open(env("DB_PATH", "chat.db"))
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()

	api, err := httpapi.New(httpapi.Config{
		AllowedOrigins: strings.FieldsFunc(os.Getenv("ALLOWED_ORIGINS"), func(r rune) bool { return r == ',' || r == ' ' }),
		ClientDir:      os.Getenv("CLIENT_DIR"),
		SecureCookie:   os.Getenv("SECURE_COOKIE") == "1",
	}, st, hub.New(st), tokens)
	if err != nil {
		log.Fatal(err)
	}
	addr := ":" + env("PORT", "8080")
	srv := &http.Server{Addr: addr, Handler: api.Handler(), ReadHeaderTimeout: 10 * time.Second}
	log.Printf("chat server listening on %s", addr)
	log.Fatal(srv.ListenAndServe())
}
