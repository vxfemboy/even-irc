package store

import (
	"bytes"
	"path/filepath"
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
