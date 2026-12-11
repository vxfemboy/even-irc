package store

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStoreRoundTripAndEncryption(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, 32)
	dbPath := filepath.Join(t.TempDir(), "test.db")

	s, err := Open(dbPath, key)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	want := Pairing{
		PairToken:      "tok-123",
		RecipientID:    "recip-abc",
		SojuWsURL:      "wss://irc.example.com/ws",
		Username:       "alice",
		Password:       "s3cr3t-pass",
		Nick:           "alice",
		PinnedChannels: []string{"#even", "#ops"},
		LastNotifiedAt: now,
		NotifiedMsgIDs: []string{"m1", "m2"},
	}

	if err := s.UpsertPairing(want); err != nil {
		t.Fatalf("UpsertPairing: %v", err)
	}

	got, err := s.GetByToken("tok-123")
	if err != nil {
		t.Fatalf("GetByToken: %v", err)
	}
	if got.Password != want.Password || got.Username != want.Username || got.RecipientID != want.RecipientID {
		t.Fatalf("GetByToken mismatch: got %+v, want %+v", got, want)
	}
	if len(got.PinnedChannels) != 2 || got.PinnedChannels[0] != "#even" {
		t.Fatalf("PinnedChannels mismatch: %+v", got.PinnedChannels)
	}

	// Verify password is not stored in plaintext in SQLite
	var rawEnc []byte
	if err := s.db.QueryRow(`SELECT password_enc FROM pairings WHERE pair_token = ?`, "tok-123").Scan(&rawEnc); err != nil {
		t.Fatalf("raw query: %v", err)
	}
	if bytes.Contains(rawEnc, []byte("s3cr3t-pass")) {
		t.Fatal("password stored in plaintext")
	}

	byRecip, err := s.GetByRecipientID("recip-abc")
	if err != nil || byRecip.PairToken != "tok-123" {
		t.Fatalf("GetByRecipientID: got %+v, err %v", byRecip, err)
	}

	next := now.Add(time.Minute)
	if err := s.UpdateNotifyCursor("tok-123", next, []string{"m2", "m3"}); err != nil {
		t.Fatalf("UpdateNotifyCursor: %v", err)
	}
	updated, err := s.GetByToken("tok-123")
	if err != nil {
		t.Fatalf("GetByToken after cursor: %v", err)
	}
	if !updated.LastNotifiedAt.Equal(next) || len(updated.NotifiedMsgIDs) != 2 || updated.NotifiedMsgIDs[1] != "m3" {
		t.Fatalf("cursor mismatch: %+v", updated)
	}
}

func TestStoreWALBusyTimeoutConcurrencyAndRecipientDedup(t *testing.T) {
	key := bytes.Repeat([]byte{0x43}, 32)
	dbPath := filepath.Join(t.TempDir(), "conc.db")

	s, err := Open(dbPath, key)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	var journalMode string
	if err := s.db.QueryRow(`PRAGMA journal_mode;`).Scan(&journalMode); err != nil {
		t.Fatalf("pragma journal_mode: %v", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Fatalf("expected WAL journal_mode, got %q", journalMode)
	}
	var busyTimeout int
	if err := s.db.QueryRow(`PRAGMA busy_timeout;`).Scan(&busyTimeout); err != nil {
		t.Fatalf("pragma busy_timeout: %v", err)
	}
	if busyTimeout != 5000 {
		t.Fatalf("expected busy_timeout=5000, got %d", busyTimeout)
	}

	// UpsertPairingClean deduplicates rows with the same recipient_id
	if err := s.UpsertPairing(Pairing{
		PairToken:   "tok-old",
		RecipientID: "recip-1",
		SojuWsURL:   "wss://irc.example.com/ws",
		Username:    "alice",
		Password:    "pw",
		Nick:        "alice",
	}); err != nil {
		t.Fatal(err)
	}
	removed, err := s.UpsertPairingClean(Pairing{
		PairToken:   "tok-new",
		RecipientID: "recip-1",
		SojuWsURL:   "wss://irc.example.com/ws",
		Username:    "alice",
		Password:    "pw2",
		Nick:        "alice",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 1 || removed[0] != "tok-old" {
		t.Fatalf("expected removed [tok-old], got %v", removed)
	}
	if _, err := s.GetByToken("tok-old"); err != ErrNotFound {
		t.Fatalf("expected tok-old deleted, got err=%v", err)
	}
	got, err := s.GetByRecipientID("recip-1")
	if err != nil || got.PairToken != "tok-new" {
		t.Fatalf("expected GetByRecipientID to return tok-new, got %+v err=%v", got, err)
	}

	// Concurrent reads and writes must not trigger SQLITE_BUSY or data races
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			tok := fmt.Sprintf("tok-g-%d", id)
			for i := 0; i < 10; i++ {
				if err := s.UpsertPairing(Pairing{
					PairToken: tok,
					SojuWsURL: "wss://irc.example.com/ws",
					Username:  "alice",
					Password:  "pw",
					Nick:      "alice",
				}); err != nil {
					t.Errorf("concurrent upsert: %v", err)
				}
				if err := s.UpdateNotifyCursor(tok, time.Now().UTC(), []string{fmt.Sprintf("m-%d", i)}); err != nil {
					t.Errorf("concurrent cursor: %v", err)
				}
				if _, err := s.GetByToken(tok); err != nil {
					t.Errorf("concurrent get: %v", err)
				}
			}
		}(g)
	}
	wg.Wait()
}
