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

	// Valid pair ignores unauthenticated client-supplied pairToken + query param auth + widget 30s cache
	pReq := httptest.NewRequest(http.MethodPost, "/api/pair", bytes.NewBufferString(`{"pairToken":"tok-1","sojuWsUrl":"wss://x/ws","username":"alice","password":"pw","pinnedChannels":["#even"]}`))
	pRec := httptest.NewRecorder()
	h.ServeHTTP(pRec, pReq)
	if pRec.Code != http.StatusOK {
		t.Fatalf("pair failed: %d %s", pRec.Code, pRec.Body.String())
	}
	var edgePair struct {
		PairToken string `json:"pairToken"`
	}
	_ = json.Unmarshal(pRec.Body.Bytes(), &edgePair)
	if edgePair.PairToken == "" || edgePair.PairToken == "tok-1" {
		t.Fatalf("expected fresh server-generated pairToken, got %q", edgePair.PairToken)
	}

	// Two widget requests should hit cache on second call
	for i := 0; i < 2; i++ {
		wReq := httptest.NewRequest(http.MethodGet, "/api/widget?token="+edgePair.PairToken, nil)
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
	bigReq.Header.Set("Authorization", "Bearer "+edgePair.PairToken)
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

	pReq := httptest.NewRequest(http.MethodPost, "/api/pair", bytes.NewBufferString(`{"sojuWsUrl":"wss://x/ws","username":"alice","password":"pw","nick":"alice","pinnedChannels":["#even"]}`))
	pRec := httptest.NewRecorder()
	h.ServeHTTP(pRec, pReq)
	if pRec.Code != http.StatusOK {
		t.Fatalf("pair failed: %d", pRec.Code)
	}
	var concPair struct {
		PairToken string `json:"pairToken"`
	}
	_ = json.Unmarshal(pRec.Body.Bytes(), &concPair)
	if concPair.PairToken == "" {
		t.Fatal("missing pairToken")
	}

	// Widget call (also exercises deadline)
	wReq := httptest.NewRequest(http.MethodGet, "/api/widget?token="+concPair.PairToken, nil)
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
			nReq := httptest.NewRequest(http.MethodPost, "/api/notify?token="+concPair.PairToken, nil)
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

func TestPairSecurityRecipientDedupAndCursorPreservation(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "pairsec.db"), bytes.Repeat([]byte{5}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	tMsg := time.Now().UTC().Truncate(time.Millisecond)
	irc := &fakeIRC{snap: &ircclient.Snapshot{
		Buffers:  []ircclient.BufferSummary{{Name: "#even", Unread: 1}},
		Messages: []ircclient.ChatMessage{{MsgID: "m-keep", Target: "#even", Sender: "bob", Text: "hi alice", Time: tMsg}},
	}}
	h := NewServer(st, irc, &fakeSTT{}, "*")

	// 1. Initial pair
	req1 := httptest.NewRequest(http.MethodPost, "/api/pair", bytes.NewBufferString(`{"sojuWsUrl":"wss://x/ws","username":"alice","password":"pw","nick":"alice","pinnedChannels":["#even"],"recipientId":"recip-dup"}`))
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("pair 1 failed: %d %s", rec1.Code, rec1.Body.String())
	}
	var resp1 struct {
		PairToken string `json:"pairToken"`
	}
	_ = json.Unmarshal(rec1.Body.Bytes(), &resp1)

	// Populate widget cache + advance notify cursor
	wReq := httptest.NewRequest(http.MethodGet, "/api/widget", nil)
	wReq.Header.Set("X-EvenHub-Recipient-Id", "recip-dup")
	wRec := httptest.NewRecorder()
	h.ServeHTTP(wRec, wReq)
	if wRec.Code != http.StatusOK {
		t.Fatalf("widget 1 failed: %d", wRec.Code)
	}
	nReq := httptest.NewRequest(http.MethodPost, "/api/notify", nil)
	nReq.Header.Set("Authorization", "Bearer "+resp1.PairToken)
	nRec := httptest.NewRecorder()
	h.ServeHTTP(nRec, nReq)
	if nRec.Code != http.StatusOK || !bytes.Contains(nRec.Body.Bytes(), []byte("m-keep")) {
		t.Fatalf("notify 1 unexpected: %d %s", nRec.Code, nRec.Body.String())
	}

	// 2. Unauthenticated overwrite attempt with existing pairToken must NOT overwrite existing row
	reqHijack := httptest.NewRequest(http.MethodPost, "/api/pair", bytes.NewBufferString(`{"pairToken":"`+resp1.PairToken+`","sojuWsUrl":"wss://evil/ws","username":"mallory","password":"pw"}`))
	recHijack := httptest.NewRecorder()
	h.ServeHTTP(recHijack, reqHijack)
	if recHijack.Code != http.StatusOK {
		t.Fatalf("hijack attempt status: %d", recHijack.Code)
	}
	var respHijack struct {
		PairToken string `json:"pairToken"`
	}
	_ = json.Unmarshal(recHijack.Body.Bytes(), &respHijack)
	if respHijack.PairToken == resp1.PairToken || respHijack.PairToken == "" {
		t.Fatalf("unauthenticated caller reused existing pairToken %q", resp1.PairToken)
	}
	orig, err := st.GetByToken(resp1.PairToken)
	if err != nil || orig.Username != "alice" {
		t.Fatalf("original pairing overwritten: %+v err=%v", orig, err)
	}

	// 3. Authenticated update with matching Bearer + pairToken updates in place and preserves cursor
	reqAuthUpd := httptest.NewRequest(http.MethodPost, "/api/pair", bytes.NewBufferString(`{"pairToken":"`+resp1.PairToken+`","recipientId":"recip-dup","sojuWsUrl":"wss://x/ws","username":"alice","password":"pw2","pinnedChannels":["#ops"]}`))
	reqAuthUpd.Header.Set("Authorization", "Bearer "+resp1.PairToken)
	recAuthUpd := httptest.NewRecorder()
	h.ServeHTTP(recAuthUpd, reqAuthUpd)
	if recAuthUpd.Code != http.StatusOK {
		t.Fatalf("auth update failed: %d %s", recAuthUpd.Code, recAuthUpd.Body.String())
	}
	var respAuthUpd struct {
		PairToken string `json:"pairToken"`
	}
	_ = json.Unmarshal(recAuthUpd.Body.Bytes(), &respAuthUpd)
	if respAuthUpd.PairToken != resp1.PairToken {
		t.Fatalf("authenticated update rotated token: got %q, want %q", respAuthUpd.PairToken, resp1.PairToken)
	}
	afterAuthUpd, err := st.GetByToken(resp1.PairToken)
	if err != nil || len(afterAuthUpd.NotifiedMsgIDs) != 1 || afterAuthUpd.NotifiedMsgIDs[0] != "m-keep" || !afterAuthUpd.LastNotifiedAt.Equal(tMsg) {
		t.Fatalf("cursor not preserved on auth update: %+v", afterAuthUpd)
	}

	// 4. Re-pair with same recipientId + same user without pairToken preserves cursor, cleans up old row, and invalidates widgetCache
	irc.snap = &ircclient.Snapshot{
		Buffers:  []ircclient.BufferSummary{{Name: "#ops", Unread: 2, LastMessage: "<bob> new"}},
		Messages: []ircclient.ChatMessage{{MsgID: "m-keep", Target: "#ops", Sender: "bob", Text: "hi alice", Time: tMsg}},
	}
	reqRePair := httptest.NewRequest(http.MethodPost, "/api/pair", bytes.NewBufferString(`{"recipientId":"recip-dup","sojuWsUrl":"wss://x/ws","username":"alice","password":"pw3","pinnedChannels":["#ops"]}`))
	recRePair := httptest.NewRecorder()
	h.ServeHTTP(recRePair, reqRePair)
	if recRePair.Code != http.StatusOK {
		t.Fatalf("re-pair failed: %d", recRePair.Code)
	}
	var respRePair struct {
		PairToken string `json:"pairToken"`
	}
	_ = json.Unmarshal(recRePair.Body.Bytes(), &respRePair)
	if respRePair.PairToken == "" || respRePair.PairToken == resp1.PairToken {
		t.Fatalf("expected new pairToken on re-pair without Bearer, got %q", respRePair.PairToken)
	}
	if _, err := st.GetByToken(resp1.PairToken); err != store.ErrNotFound {
		t.Fatalf("expected old row for recip-dup removed, got err=%v", err)
	}
	byRecip, err := st.GetByRecipientID("recip-dup")
	if err != nil || byRecip.PairToken != respRePair.PairToken {
		t.Fatalf("GetByRecipientID returned stale row: %+v err=%v", byRecip, err)
	}
	if len(byRecip.NotifiedMsgIDs) != 1 || byRecip.NotifiedMsgIDs[0] != "m-keep" {
		t.Fatalf("expected cursor preserved for same user re-pair: %+v", byRecip)
	}
	// Widget via X-EvenHub-Recipient-Id must serve fresh #ops snapshot, not stale #even cache
	wRec2 := httptest.NewRecorder()
	h.ServeHTTP(wRec2, wReq)
	if wRec2.Code != http.StatusOK || !bytes.Contains(wRec2.Body.Bytes(), []byte("#ops")) {
		t.Fatalf("expected refreshed widget payload for #ops, got %d %s", wRec2.Code, wRec2.Body.String())
	}

	// 5. Re-pair with same recipientId + DIFFERENT user resets cursor
	reqDiff := httptest.NewRequest(http.MethodPost, "/api/pair", bytes.NewBufferString(`{"recipientId":"recip-dup","sojuWsUrl":"wss://x/ws","username":"carol","password":"pw4","pinnedChannels":["#ops"]}`))
	recDiff := httptest.NewRecorder()
	h.ServeHTTP(recDiff, reqDiff)
	if recDiff.Code != http.StatusOK {
		t.Fatalf("diff-user re-pair failed: %d", recDiff.Code)
	}
	byRecipDiff, err := st.GetByRecipientID("recip-dup")
	if err != nil || byRecipDiff.Username != "carol" || len(byRecipDiff.NotifiedMsgIDs) != 0 {
		t.Fatalf("expected reset cursor for different user, got %+v err=%v", byRecipDiff, err)
	}
}

func TestPairRejectsIRCInjectionPayloads(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "inj.db"), bytes.Repeat([]byte{6}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := NewServer(st, &fakeIRC{}, &fakeSTT{}, "*")

	badBodies := []string{
		`{"sojuWsUrl":"http://x/ws","username":"alice","password":"pw"}`,
		`{"sojuWsUrl":"wss://x/ws\r\n","username":"alice","password":"pw"}`,
		`{"sojuWsUrl":"wss://x/ws","username":"alice\r\nQUIT","password":"pw"}`,
		`{"sojuWsUrl":"wss://x/ws","username":"alice bob","password":"pw"}`,
		`{"sojuWsUrl":"wss://x/ws","username":"alice","password":"pw","nick":"alice\nbad"}`,
		`{"sojuWsUrl":"wss://x/ws","username":"alice","password":"pw\u0000bad"}`,
		`{"sojuWsUrl":"wss://x/ws","username":"alice","password":"pw","pinnedChannels":["#even\r\nQUIT"]}`,
		`{"sojuWsUrl":"wss://x/ws","username":"alice","password":"pw","pinnedChannels":["#even #bad"]}`,
		`{"sojuWsUrl":"wss://x/ws","username":"alice","password":"pw","recipientId":"r1\n"}`,
	}
	for i, body := range badBodies {
		req := httptest.NewRequest(http.MethodPost, "/api/pair", bytes.NewBufferString(body))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("case %d (%s): expected 400, got %d (%s)", i, body, rec.Code, rec.Body.String())
		}
	}
}

func TestNotifyPersistsDedupWhenTimeTagsMissingOrOlder(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "notime.db"), bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cursorAt := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	if err := st.UpsertPairing(store.Pairing{
		PairToken:      "tok-notime",
		SojuWsURL:      "wss://x/ws",
		Username:       "alice",
		Password:       "pw",
		Nick:           "alice",
		LastNotifiedAt: cursorAt,
	}); err != nil {
		t.Fatal(err)
	}

	// Case A: zero Time (missing time tag) -> items returned once, dedup persisted, timestamp preserved
	irc := &fakeIRC{
		snap: &ircclient.Snapshot{
			Messages: []ircclient.ChatMessage{{MsgID: "m-notime", Target: "#even", Sender: "bob", Text: "hey alice"}},
		},
	}
	h := NewServer(st, irc, &fakeSTT{}, "*")

	nReq1 := httptest.NewRequest(http.MethodPost, "/api/notify?token=tok-notime", nil)
	nRec1 := httptest.NewRecorder()
	h.ServeHTTP(nRec1, nReq1)
	if nRec1.Code != http.StatusOK || !bytes.Contains(nRec1.Body.Bytes(), []byte("m-notime")) {
		t.Fatalf("expected notification on first poll: %d %s", nRec1.Code, nRec1.Body.String())
	}

	pAfter1, err := st.GetByToken("tok-notime")
	if err != nil {
		t.Fatal(err)
	}
	if !pAfter1.LastNotifiedAt.Equal(cursorAt) || len(pAfter1.NotifiedMsgIDs) != 1 || pAfter1.NotifiedMsgIDs[0] != "m-notime" {
		t.Fatalf("unexpected cursor after zero-time notify: %+v", pAfter1)
	}

	// Second poll must deduplicate and emit 0 notifications
	nReq2 := httptest.NewRequest(http.MethodPost, "/api/notify?token=tok-notime", nil)
	nRec2 := httptest.NewRecorder()
	h.ServeHTTP(nRec2, nReq2)
	var body2 struct {
		Notifications []notify.Item `json:"notifications"`
	}
	_ = json.Unmarshal(nRec2.Body.Bytes(), &body2)
	if len(body2.Notifications) != 0 {
		t.Fatalf("expected 0 notifications on second poll, got %+v", body2.Notifications)
	}

	// Case B: older timestamp than LastNotifiedAt must NOT move LastNotifiedAt backwards
	olderTime := cursorAt.Add(-10 * time.Minute)
	irc.snap = &ircclient.Snapshot{
		Messages: []ircclient.ChatMessage{{MsgID: "m-older", Target: "#even", Sender: "carol", Text: "alice look", Time: olderTime}},
	}
	nReq3 := httptest.NewRequest(http.MethodPost, "/api/notify?token=tok-notime", nil)
	nRec3 := httptest.NewRecorder()
	h.ServeHTTP(nRec3, nReq3)
	if nRec3.Code != http.StatusOK || !bytes.Contains(nRec3.Body.Bytes(), []byte("m-older")) {
		t.Fatalf("expected m-older notification: %d %s", nRec3.Code, nRec3.Body.String())
	}
	pAfter3, err := st.GetByToken("tok-notime")
	if err != nil {
		t.Fatal(err)
	}
	if !pAfter3.LastNotifiedAt.Equal(cursorAt) {
		t.Fatalf("expected LastNotifiedAt to remain %v (not rewind to %v), got %v", cursorAt, olderTime, pAfter3.LastNotifiedAt)
	}
}
