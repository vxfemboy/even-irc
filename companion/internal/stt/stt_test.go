package stt

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWrapPCM16kMonoWAV(t *testing.T) {
	pcm := make([]byte, 3200) // 100ms @ 16kHz 16-bit mono
	for i := range pcm {
		pcm[i] = byte(i % 251)
	}
	wav := WrapPCM16kMonoWAV(pcm)
	if len(wav) != 44+len(pcm) {
		t.Fatalf("unexpected wav length: %d", len(wav))
	}
	if string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		t.Fatalf("invalid RIFF/WAVE header")
	}
	if chunkSize := binary.LittleEndian.Uint32(wav[4:8]); chunkSize != uint32(36+len(pcm)) {
		t.Fatalf("expected RIFF chunk size %d, got %d", 36+len(pcm), chunkSize)
	}
	if string(wav[12:16]) != "fmt " {
		t.Fatalf("expected fmt subchunk, got %q", wav[12:16])
	}
	if fmtSize := binary.LittleEndian.Uint32(wav[16:20]); fmtSize != 16 {
		t.Fatalf("expected fmt size 16, got %d", fmtSize)
	}
	if audioFormat := binary.LittleEndian.Uint16(wav[20:22]); audioFormat != 1 {
		t.Fatalf("expected PCM format 1, got %d", audioFormat)
	}
	if channels := binary.LittleEndian.Uint16(wav[22:24]); channels != 1 {
		t.Fatalf("expected 1 channel, got %d", channels)
	}
	if sr := binary.LittleEndian.Uint32(wav[24:28]); sr != 16000 {
		t.Fatalf("expected 16000Hz, got %d", sr)
	}
	if byteRate := binary.LittleEndian.Uint32(wav[28:32]); byteRate != 32000 {
		t.Fatalf("expected byteRate 32000, got %d", byteRate)
	}
	if blockAlign := binary.LittleEndian.Uint16(wav[32:34]); blockAlign != 2 {
		t.Fatalf("expected blockAlign 2, got %d", blockAlign)
	}
	if bps := binary.LittleEndian.Uint16(wav[34:36]); bps != 16 {
		t.Fatalf("expected 16 bitsPerSample, got %d", bps)
	}
	if string(wav[36:40]) != "data" {
		t.Fatalf("expected data subchunk, got %q", wav[36:40])
	}
	if dataSize := binary.LittleEndian.Uint32(wav[40:44]); dataSize != uint32(len(pcm)) {
		t.Fatalf("expected data size %d, got %d", len(pcm), dataSize)
	}
	if !bytes.Equal(wav[44:], pcm) {
		t.Fatalf("PCM payload mismatch")
	}
}

func TestOpenAICompatTranscriber(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("missing auth header: %q", r.Header.Get("Authorization"))
		}
		if err := r.ParseMultipartForm(10 << 20); err != nil {
			t.Errorf("ParseMultipartForm: %v", err)
		}
		if r.FormValue("model") != "whisper-1" {
			t.Errorf("unexpected model: %q", r.FormValue("model"))
		}
		f, fh, err := r.FormFile("file")
		if err != nil {
			t.Fatalf("FormFile: %v", err)
		}
		defer f.Close()
		if fh.Filename != "speech.wav" {
			t.Errorf("unexpected filename: %q", fh.Filename)
		}
		uploaded, err := io.ReadAll(f)
		if err != nil {
			t.Fatalf("ReadAll file: %v", err)
		}
		if len(uploaded) != 44+3200 || string(uploaded[:4]) != "RIFF" {
			t.Errorf("expected WAV-wrapped 3244 bytes, got %d bytes", len(uploaded))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text": "  hello from glasses  "}`))
	}))
	defer srv.Close()

	tr := NewOpenAICompatTranscriber(srv.URL, "test-key", "whisper-1")
	text, err := tr.Transcribe(context.Background(), make([]byte, 3200), "audio/pcm")
	if err != nil {
		t.Fatalf("Transcribe: %v", err)
	}
	if text != "hello from glasses" {
		t.Fatalf("unexpected text: %q", text)
	}
}

func TestOpenAICompatTranscriber_WAVPassthroughAndDefaultModel(t *testing.T) {
	preWrapped := WrapPCM16kMonoWAV(make([]byte, 640))
	var gotAuth string
	var gotModel string
	var gotPayload []byte

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if err := r.ParseMultipartForm(10 << 20); err != nil {
			t.Errorf("ParseMultipartForm: %v", err)
		}
		gotModel = r.FormValue("model")
		f, _, err := r.FormFile("file")
		if err != nil {
			t.Fatalf("FormFile: %v", err)
		}
		defer f.Close()
		gotPayload, _ = io.ReadAll(f)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text": "ok"}`))
	}))
	defer srv.Close()

	tr := NewOpenAICompatTranscriber(srv.URL, "", "")
	text, err := tr.Transcribe(context.Background(), preWrapped, "audio/wav")
	if err != nil {
		t.Fatalf("Transcribe: %v", err)
	}
	if text != "ok" {
		t.Fatalf("unexpected text: %q", text)
	}
	if gotAuth != "" {
		t.Fatalf("expected empty Authorization header when APIKey is empty, got %q", gotAuth)
	}
	if gotModel != "whisper-1" {
		t.Fatalf("expected default model whisper-1, got %q", gotModel)
	}
	if !bytes.Equal(gotPayload, preWrapped) {
		t.Fatalf("expected pre-wrapped WAV to be passed through without double-wrapping")
	}
}

func TestOpenAICompatTranscriber_Errors(t *testing.T) {
	t.Run("missing APIURL", func(t *testing.T) {
		tr := NewOpenAICompatTranscriber("", "k", "")
		if _, err := tr.Transcribe(context.Background(), []byte{1, 2}, "audio/pcm"); err == nil {
			t.Fatal("expected error for empty APIURL")
		}
	})

	t.Run("empty audio", func(t *testing.T) {
		tr := NewOpenAICompatTranscriber("http://example.invalid", "k", "")
		if _, err := tr.Transcribe(context.Background(), nil, "audio/pcm"); err == nil {
			t.Fatal("expected error for empty audio")
		}
	})

	t.Run("exceeds MaxAudioBytes", func(t *testing.T) {
		tr := NewOpenAICompatTranscriber("http://example.invalid", "k", "")
		oversized := make([]byte, MaxAudioBytes+1)
		if _, err := tr.Transcribe(context.Background(), oversized, "audio/pcm"); err == nil {
			t.Fatal("expected error for oversized audio")
		}
	})

	t.Run("upstream error status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "bad gateway", http.StatusBadGateway)
		}))
		defer srv.Close()

		tr := NewOpenAICompatTranscriber(srv.URL, "k", "")
		_, err := tr.Transcribe(context.Background(), make([]byte, 100), "audio/pcm")
		if err == nil || !strings.Contains(err.Error(), "502") {
			t.Fatalf("expected 502 error, got %v", err)
		}
	})

	t.Run("invalid JSON response", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`not-json`))
		}))
		defer srv.Close()

		tr := NewOpenAICompatTranscriber(srv.URL, "k", "")
		if _, err := tr.Transcribe(context.Background(), make([]byte, 100), "audio/pcm"); err == nil {
			t.Fatal("expected JSON unmarshal error")
		}
	})
}
