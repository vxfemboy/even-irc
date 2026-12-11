package main

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"net/http"
	"os"
	"time"

	"soju-evenhub/internal/httpapi"
	"soju-evenhub/internal/ircclient"
	"soju-evenhub/internal/store"
	"soju-evenhub/internal/stt"
)

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	listenAddr := envOr("LISTEN_ADDR", ":8080")
	dbPath := envOr("DB_PATH", "./soju-evenhub.db")
	rawKey := os.Getenv("ENCRYPTION_KEY")
	var encKey []byte
	if b, err := hex.DecodeString(rawKey); err == nil && len(b) == 32 {
		encKey = b
	} else {
		if rawKey == "" {
			log.Println("WARNING: ENCRYPTION_KEY not set; using ephemeral development key")
			rawKey = "dev-ephemeral-key-change-me"
		}
		sum := sha256.Sum256([]byte(rawKey))
		encKey = sum[:]
	}

	st, err := store.Open(dbPath, encKey)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer st.Close()

	tr := stt.NewOpenAICompatTranscriber(
		os.Getenv("STT_API_URL"),
		os.Getenv("STT_API_KEY"),
		envOr("STT_MODEL", "whisper-1"),
	)
	handler := httpapi.NewServer(st, &ircclient.WSClient{}, tr, envOr("ALLOWED_ORIGINS", "*"))

	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	log.Printf("soju-evenhub listening on %s", listenAddr)
	if err := srv.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}
