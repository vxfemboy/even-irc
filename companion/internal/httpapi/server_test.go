package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"soju-evenhub/internal/ircclient"
	"soju-evenhub/internal/notify"
	"soju-evenhub/internal/store"
	"soju-evenhub/internal/stt"
)

type fakeIRC struct {
	mu           sync.Mutex
	snap         *ircclient.Snapshot
	verifyErr    error
	fetchErr     error
	fetchCalls   int
	sawDeadlines []bool
	onFetch      func()
}

func (f *fakeIRC) VerifyLogin(ctx context.Context, wsURL, username, password, nick string) error {
	_, ok := ctx.Deadline()
	f.mu.Lock()
	f.sawDeadlines = append(f.sawDeadlines, ok)
	f.mu.Unlock()
	return f.verifyErr
}

func (f *fakeIRC) FetchSnapshot(ctx context.Context, wsURL, username, password, nick string, targets []string, since time.Time) (*ircclient.Snapshot, error) {
	_, ok := ctx.Deadline()
	f.mu.Lock()
	f.fetchCalls++
	f.sawDeadlines = append(f.sawDeadlines, ok)
	hook := f.onFetch
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	if f.fetchErr != nil {
		return nil, f.fetchErr
	}
	return f.snap, nil
}

type fakeSTT struct {
	text string
	err  error
}

func (f *fakeSTT) Transcribe(ctx context.Context, audio []byte, contentType string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return f.text, nil
}

func TestHTTPAPIFlow(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"), bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	now := time.Now().UTC()
	irc := &fakeIRC{snap: &ircclient.Snapshot{
		Buffers:  []ircclient.BufferSummary{{Name: "#even", Unread: 1, LastMessage: "<bob> hi alice"}},
		Messages: []ircclient.ChatMessage{{MsgID: "m1", Target: "#even", Sender: "bob", Text: "hi alice", Time: now}},
	}}
	h := NewServer(st, irc, &fakeSTT{text: "hello irc"}, "*")

	// 1. Pair
	pairBody := `{"sojuWsUrl":"wss://irc.example.com/ws","username":"alice","password":"pw","nick":"alice","pinnedChannels":["#even"],"recipientId":"recip-1"}`
	req := httptest.NewRequest(http.MethodPost, "/api/pair", bytes.NewBufferString(pairBody))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("pair status %d: %s", rec.Code, rec.Body.String())
	}
	var pairResp struct {
		PairToken string `json:"pairToken"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &pairResp)
	if pairResp.PairToken == "" {
		t.Fatal("missing pairToken")
	}

	// 2. Widget via X-EvenHub-Recipient-Id
	wReq := httptest.NewRequest(http.MethodGet, "/api/widget", nil)
	wReq.Header.Set("X-EvenHub-Recipient-Id", "recip-1")
	wRec := httptest.NewRecorder()
	h.ServeHTTP(wRec, wReq)
	if wRec.Code != http.StatusOK || !bytes.Contains(wRec.Body.Bytes(), []byte("IRC · 1 unread")) {
		t.Fatalf("widget status %d: %s", wRec.Code, wRec.Body.String())
	}

	// 3. Notify via X-EvenHub-Recipient-Id
	nReq := httptest.NewRequest(http.MethodPost, "/api/notify", nil)
	nReq.Header.Set("X-EvenHub-Recipient-Id", "recip-1")
	nRec := httptest.NewRecorder()
	h.ServeHTTP(nRec, nReq)
	if nRec.Code != http.StatusOK || !bytes.Contains(nRec.Body.Bytes(), []byte("hi alice")) {
		t.Fatalf("notify status %d: %s", nRec.Code, nRec.Body.String())
	}

	// 4. STT via Bearer token
	sReq := httptest.NewRequest(http.MethodPost, "/api/stt", bytes.NewReader(make([]byte, 3200)))
	sReq.Header.Set("Authorization", "Bearer "+pairResp.PairToken)
	sReq.Header.Set("Content-Type", "audio/pcm")
	sRec := httptest.NewRecorder()
	h.ServeHTTP(sRec, sReq)
	if sRec.Code != http.StatusOK || !bytes.Contains(sRec.Body.Bytes(), []byte("hello irc")) {
		t.Fatalf("stt status %d: %s", sRec.Code, sRec.Body.String())
	}
}

func TestHTTPAPIEdgeCases(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "edge.db"), bytes.Repeat([]byte{2}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	irc := &fakeIRC{snap: &ircclient.Snapshot{
		Buffers: []ircclient.BufferSummary{{Name: "#even", Unread: 0}},
	}}
	h := NewServer(st, irc, &fakeSTT{text: "ok"}, "https://app.example.com")

	// Healthz + CORS
	hReq := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	hRec := httptest.NewRecorder()
	h.ServeHTTP(hRec, hReq)
	if hRec.Code != http.StatusOK || hRec.Body.String() != "ok" {
		t.Fatalf("healthz unexpected: %d %q", hRec.Code, hRec.Body.String())
	}
	if got := hRec.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example.com" {
		t.Fatalf("unexpected CORS origin header: %q", got)
	}

	// OPTIONS preflight
	optReq := httptest.NewRequest(http.MethodOptions, "/api/pair", nil)
	optRec := httptest.NewRecorder()
	h.ServeHTTP(optRec, optReq)
	if optRec.Code != http.StatusNoContent {
		t.Fatalf("options status %d", optRec.Code)
	}

	// Unpaired widget/notify/stt return 401
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/widget"},
		{http.MethodPost, "/api/notify"},
		{http.MethodPost, "/api/stt"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s expected 401, got %d", tc.method, tc.path, rec.Code)
		}
	}

	// Pair missing fields -> 400
	badReq := httptest.NewRequest(http.MethodPost, "/api/pair", bytes.NewBufferString(`{"username":"alice"}`))
	badRec := httptest.NewRecorder()
	h.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("missing fields expected 400, got %d", badRec.Code)
	}

	// Pair invalid login -> 401
	irc.verifyErr = errors.New("bad credentials")
	unauthReq := httptest.NewRequest(http.MethodPost, "/api/pair", bytes.NewBufferString(`{"sojuWsUrl":"wss://x/ws","username":"alice","password":"wrong"}`))
	unauthRec := httptest.NewRecorder()
	h.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("verify fail expected 401, got %d", unauthRec.Code)
	}
	irc.verifyErr = nil

	// Valid pair with token + query param auth + widget 30s cache
	pReq := httptest.NewRequest(http.MethodPost, "/api/pair", bytes.NewBufferString(`{"pairToken":"tok-1","sojuWsUrl":"wss://x/ws","username":"alice","password":"pw","pinnedChannels":["#even"]}`))
	pRec := httptest.NewRecorder()
	h.ServeHTTP(pRec, pReq)
	if pRec.Code != http.StatusOK {
		t.Fatalf("pair failed: %d %s", pRec.Code, pRec.Body.String())
	}

	// Two widget requests should hit cache on second call
	for i := 0; i < 2; i++ {
		wReq := httptest.NewRequest(http.MethodGet, "/api/widget?token=tok-1", nil)
		wRec := httptest.NewRecorder()
		h.ServeHTTP(wRec, wReq)
		if wRec.Code != http.StatusOK {
			t.Fatalf("widget %d failed: %d", i, wRec.Code)
		}
	}
	if irc.fetchCalls != 1 {
		t.Fatalf("expected 1 FetchSnapshot due to 30s cache, got %d", irc.fetchCalls)
	}

	// Oversized STT payload -> 413
	bigReq := httptest.NewRequest(http.MethodPost, "/api/stt", bytes.NewReader(make([]byte, stt.MaxAudioBytes+1)))
	bigReq.Header.Set("Authorization", "Bearer tok-1")
	bigRec := httptest.NewRecorder()
	h.ServeHTTP(bigRec, bigReq)
	if bigRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized audio expected 413, got %d", bigRec.Code)
	}
}

func TestIRCContextDeadlinesAndNotifySerialization(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "conc.db"), bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	now := time.Now().UTC()
	irc := &fakeIRC{
		snap: &ircclient.Snapshot{
			Buffers:  []ircclient.BufferSummary{{Name: "#even", Unread: 1}},
			Messages: []ircclient.ChatMessage{{MsgID: "m-conc", Target: "#even", Sender: "bob", Text: "ping alice", Time: now}},
		},
		onFetch: func() {
			time.Sleep(25 * time.Millisecond)
		},
	}
	h := NewServer(st, irc, &fakeSTT{text: "ok"}, "*")

	pReq := httptest.NewRequest(http.MethodPost, "/api/pair", bytes.NewBufferString(`{"pairToken":"tok-c","sojuWsUrl":"wss://x/ws","username":"alice","password":"pw","nick":"alice","pinnedChannels":["#even"]}`))
	pRec := httptest.NewRecorder()
	h.ServeHTTP(pRec, pReq)
	if pRec.Code != http.StatusOK {
		t.Fatalf("pair failed: %d", pRec.Code)
	}

	// Widget call (also exercises deadline)
	wReq := httptest.NewRequest(http.MethodGet, "/api/widget?token=tok-c", nil)
	wRec := httptest.NewRecorder()
	h.ServeHTTP(wRec, wReq)
	if wRec.Code != http.StatusOK {
		t.Fatalf("widget failed: %d", wRec.Code)
	}

	// Two concurrent notify calls must emit the message exactly once across both responses
	var wg sync.WaitGroup
	var mu sync.Mutex
	totalItems := 0
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			nReq := httptest.NewRequest(http.MethodPost, "/api/notify?token=tok-c", nil)
			nRec := httptest.NewRecorder()
			h.ServeHTTP(nRec, nReq)
			if nRec.Code != http.StatusOK {
				t.Errorf("notify status %d: %s", nRec.Code, nRec.Body.String())
				return
			}
			var body struct {
				Notifications []notify.Item `json:"notifications"`
			}
			if err := json.Unmarshal(nRec.Body.Bytes(), &body); err != nil {
				t.Errorf("unmarshal notify: %v", err)
				return
			}
			mu.Lock()
			totalItems += len(body.Notifications)
			mu.Unlock()
		}()
	}
	wg.Wait()
	if totalItems != 1 {
		t.Fatalf("expected 1 total notification across concurrent polls, got %d", totalItems)
	}

	// Verify all IRC calls received a context deadline
	irc.mu.Lock()
	deadlines := append([]bool(nil), irc.sawDeadlines...)
	irc.mu.Unlock()
	if len(deadlines) != 4 {
		t.Fatalf("expected 4 IRC calls (1 verify + 1 widget + 2 notify), got %d", len(deadlines))
	}
	for i, ok := range deadlines {
		if !ok {
			t.Fatalf("IRC call %d missing context deadline", i)
		}
	}
}

func TestNotifyCursorPersistErrorReturns500(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "err.db"), bytes.Repeat([]byte{4}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertPairing(store.Pairing{
		PairToken: "tok-err",
		SojuWsURL: "wss://x/ws",
		Username:  "alice",
		Password:  "pw",
		Nick:      "alice",
	}); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	irc := &fakeIRC{
		snap: &ircclient.Snapshot{
			Messages: []ircclient.ChatMessage{{MsgID: "m-err", Target: "#even", Sender: "bob", Text: "hi alice", Time: now}},
		},
		onFetch: func() {
			// Close DB mid-request so UpdateNotifyCursor fails.
			_ = st.Close()
		},
	}
	h := NewServer(st, irc, &fakeSTT{}, "*")
	nReq := httptest.NewRequest(http.MethodPost, "/api/notify?token=tok-err", nil)
	nRec := httptest.NewRecorder()
	h.ServeHTTP(nRec, nReq)
	if nRec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 when UpdateNotifyCursor fails, got %d: %s", nRec.Code, nRec.Body.String())
	}
}
