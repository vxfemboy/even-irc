package main

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestResolveEncryptionKey(t *testing.T) {
	k1, eph1, err := resolveEncryptionKey("")
	if err != nil {
		t.Fatalf("resolveEncryptionKey empty 1: %v", err)
	}
	k2, eph2, err := resolveEncryptionKey("")
	if err != nil {
		t.Fatalf("resolveEncryptionKey empty 2: %v", err)
	}
	if !eph1 || !eph2 {
		t.Fatal("expected ephemeral=true when ENCRYPTION_KEY is unset")
	}
	if len(k1) != 32 || len(k2) != 32 {
		t.Fatalf("expected 32-byte keys, got %d and %d", len(k1), len(k2))
	}
	if bytes.Equal(k1, k2) {
		t.Fatal("expected random ephemeral keys to differ across calls")
	}

	raw := bytes.Repeat([]byte{0xab}, 32)
	kHex, ephHex, err := resolveEncryptionKey(hex.EncodeToString(raw))
	if err != nil {
		t.Fatalf("resolveEncryptionKey hex: %v", err)
	}
	if ephHex {
		t.Fatal("expected ephemeral=false for configured hex key")
	}
	if !bytes.Equal(kHex, raw) {
		t.Fatal("decoded hex key mismatch")
	}
}
