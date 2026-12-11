package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io"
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

func resolveEncryptionKey(rawKey string) (key []byte, ephemeral bool, err error) {
	if rawKey == "" {
		key = make([]byte, 32)
		if _, err := io.ReadFull(rand.Reader, key); err != nil {
			return nil, false, err
		}
		return key, true, nil
	}
	if b, err := hex.DecodeString(rawKey); err == nil && len(b) == 32 {
		return b, false, nil
	}
	sum := sha256.Sum256([]byte(rawKey))
	return sum[:], false, nil
}

func main() {
	listenAddr := envOr("LISTEN_ADDR", ":8080")
	dbPath := envOr("DB_PATH", "./soju-evenhub.db")
	encKey, ephemeral, err := resolveEncryptionKey(os.Getenv("ENCRYPTION_KEY"))
	if err != nil {
		log.Fatalf("generate encryption key: %v", err)
	}
	if ephemeral {
		log.Println("WARNING: ENCRYPTION_KEY not set; generated random ephemeral key for this process only (existing pairings cannot be decrypted after restart)")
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
