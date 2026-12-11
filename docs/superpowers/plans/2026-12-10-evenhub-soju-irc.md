# Even Hub IRC Client for `soju` (`soju-evenhub`) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build a complete Even Realities G2 IRC client for `soju` consisting of a standalone Go companion service (`companion/`) for Dashboard Widget, Push Notifications, and Whisper STT, plus an Even Hub TypeScript/Vite Plugin + Widget (`plugin/`) with direct IRCv3 WebSocket chat and hold-to-speak voice replies.

**Architecture:** The Even Hub Plugin WebView connects directly to an unmodified `soju` bouncer over `wss://` using IRCv3 (`CAP`, `SASL`, `soju.im/bouncer-networks`, `CHATHISTORY`, `MARKREAD`, `PRIVMSG`) for real-time chat. A standalone Go companion binary (`soju-evenhub`) connects to `soju` on demand to serve Even Hub's HTTPS-only Dashboard Widget (`GET /api/widget`), Push Notifications (`POST /api/notify`), Pairing (`POST /api/pair`), and Speech-to-Text (`POST /api/stt`, forwarding 16 kHz mono PCM/WAV to an OpenAI-compatible `/v1/audio/transcriptions` endpoint).

**Tech Stack:** Go 1.25 (`modernc.org/sqlite`, `github.com/gorilla/websocket`, stdlib `net/http` & `crypto/aes`), TypeScript + Vite + Vitest, `@evenrealities/even_hub_sdk@0.0.16`, `@evenrealities/pretext`, `evenhub` CLI 0.3.1, `evenhub-simulator` 0.9.5.

## Global Constraints

- `soju` MUST remain unmodified; no custom protocol proxy for live Plugin chat.
- No quick preset replies in v1.
- `plugin/app.json` MUST set `min_sdk_version: "0.0.16"` and declare `g2-microphone` and `phone-microphone` permissions.
- Dashboard Widget `manifest.json` MUST set `data.interval: 60` (integer ≥ 60), `defaultData` text values MUST be ≤ 32 UTF-8 bytes per container, and refreshed widget text fields MUST be ≤ 512 UTF-8 bytes per container.
- Widget `card` canvas is 352×288 (`containerTotalNum: 2`); `expanded` canvas is 576×288 (`containerTotalNum: 3`); `icon.png` is 24×24 px.
- Hold-to-speak audio format is 16 kHz, signed 16-bit little-endian, mono PCM; voice send mode defaults to `confirm` (Preview & confirm) with an `instant` toggle in phone settings; recordings < 300ms are ignored and recordings are capped at 60s.
- All credentials stored in the Go companion SQLite DB MUST be encrypted at rest with AES-256-GCM.

---

## File Structure

### Go Companion (`companion/`)
- `companion/go.mod` — Go module (`soju-evenhub`) with `modernc.org/sqlite` and `github.com/gorilla/websocket`
- `companion/internal/store/store.go` — Encrypted SQLite pairing & notification cursor store
- `companion/internal/store/store_test.go` — Store unit tests
- `companion/internal/ircclient/parser.go` — IRCv3 message & tag parser
- `companion/internal/ircclient/client.go` — Short-lived IRCv3 WebSocket client for querying `soju`
- `companion/internal/ircclient/client_test.go` — Mock `soju` WebSocket integration tests
- `companion/internal/widget/widget.go` — Widget payload builder & 512-byte UTF-8 truncation
- `companion/internal/widget/widget_test.go` — Widget formatter tests
- `companion/internal/notify/notify.go` — DM & mention matcher + `msgid` deduplication
- `companion/internal/notify/notify_test.go` — Notification detector tests
- `companion/internal/stt/wav.go` — 16 kHz 16-bit LE mono PCM → RIFF/WAVE encoder
- `companion/internal/stt/transcriber.go` — OpenAI-compatible `/v1/audio/transcriptions` client
- `companion/internal/stt/stt_test.go` — WAV & Transcriber tests
- `companion/internal/httpapi/server.go` — HTTP routes (`/api/pair`, `/api/widget`, `/api/notify`, `/api/stt`), CORS, auth, 30s widget cache
- `companion/internal/httpapi/server_test.go` — HTTP API integration tests
- `companion/cmd/soju-evenhub/main.go` — CLI/env config and server entrypoint

### Even Hub Plugin & Widget (`plugin/`)
- `.gitignore` — Ignore `node_modules/`, `dist/`, `*.ehpk`, `*.db`
- `plugin/package.json` — Vite, Vitest, TypeScript, `@evenrealities/even_hub_sdk`, `@evenrealities/pretext`
- `plugin/tsconfig.json` — TypeScript config
- `plugin/vite.config.ts` — Vite + Vitest config
- `plugin/app.json` — Even Hub manifest (`min_sdk_version: "0.0.16"`, permissions, network whitelist)
- `plugin/index.html` — Phone WebView settings UI shell
- `plugin/public/widget/layout.json` — `card` (352×288) & `expanded` (576×288) layouts
- `plugin/public/widget/manifest.json` — Widget data/notify/defaultData bindings
- `plugin/public/widget/fixture.json` — Store/app preview sample data
- `plugin/public/widget/icon.png` — 24×24 monochrome status icon
- `plugin/src/irc/parser.ts` & `parser.test.ts` — IRCv3 line/tag/prefix parser
- `plugin/src/irc/store.ts` & `store.test.ts` — Multi-network buffer & 200-msg ring store
- `plugin/src/irc/client.ts` & `client.test.ts` — Direct `soju` WebSocket client (`CAP`/`SASL`/`CHATHISTORY`/`MARKREAD`/`PRIVMSG` + backoff reconnect)
- `plugin/src/audio/wav.ts` & `wav.test.ts` — PCM chunk buffer, 300ms min / 60s max guard, `/api/stt` upload
- `plugin/src/audio/voice.ts` & `voice.test.ts` — Hold-to-speak state machine (`confirm` & `instant` modes)
- `plugin/src/ui/format.ts` & `format.test.ts` — 576×288 message formatting with `@evenrealities/pretext`
- `plugin/src/ui/controller.ts` & `controller.test.ts` — Glasses UI controller (Channel List, Chat View, Voice Confirm, Contextual Menu, foreground/background persistence)
- `plugin/src/settings/settings.ts` & `settings.test.ts` — Settings persistence (`bridge.setLocalStorage`) & `/api/pair` client
- `plugin/src/main.ts` — `waitForEvenAppBridge()` bootstrap & DOM settings form wiring

---

## Task 1: Go Companion Module & Encrypted SQLite Store

**Files:**
- Create: `companion/go.mod`
- Create: `companion/internal/store/store.go`
- Test: `companion/internal/store/store_test.go`

**Interfaces:**
- Consumes: none
- Produces:
  - `type Pairing struct { PairToken, RecipientID, SojuWsURL, Username, Password, Nick string; PinnedChannels []string; LastNotifiedAt time.Time; NotifiedMsgIDs []string }`
  - `func Open(dbPath string, encKey []byte) (*Store, error)`
  - `func (s *Store) Close() error`
  - `func (s *Store) UpsertPairing(p Pairing) error`
  - `func (s *Store) GetByToken(token string) (*Pairing, error)`
  - `func (s *Store) GetByRecipientID(recipientID string) (*Pairing, error)`
  - `func (s *Store) UpdateNotifyCursor(pairToken string, lastAt time.Time, msgIDs []string) error`

- [ ] **Step 1: Initialize Go module and add dependencies**

Run:
```bash
mkdir -p companion/internal/store
cd companion && go mod init soju-evenhub && go get modernc.org/sqlite github.com/gorilla/websocket
```
Expected: `companion/go.mod` and `companion/go.sum` created cleanly.

- [ ] **Step 2: Write the failing store test**

Create `companion/internal/store/store_test.go`:
```go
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
```

- [ ] **Step 3: Run test to verify it fails**

Run: `cd companion && go test ./internal/store/...`
Expected: FAIL with undefined `Open`, `Pairing`.

- [ ] **Step 4: Implement `companion/internal/store/store.go`**

```go
package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("pairing not found")

type Pairing struct {
	PairToken      string
	RecipientID    string
	SojuWsURL      string
	Username       string
	Password       string
	Nick           string
	PinnedChannels []string
	LastNotifiedAt time.Time
	NotifiedMsgIDs []string
}

type Store struct {
	db  *sql.DB
	gcm cipher.AEAD
}

func Open(dbPath string, encKey []byte) (*Store, error) {
	if len(encKey) != 32 {
		return nil, fmt.Errorf("encryption key must be 32 bytes, got %d", len(encKey))
	}
	block, err := aes.NewCipher(encKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, err
	}
	const schema = `
	CREATE TABLE IF NOT EXISTS pairings (
		pair_token TEXT PRIMARY KEY,
		recipient_id TEXT,
		soju_ws_url TEXT NOT NULL,
		username TEXT NOT NULL,
		password_enc BLOB NOT NULL,
		nick TEXT NOT NULL,
		pinned_channels_json TEXT NOT NULL,
		last_notified_at TEXT NOT NULL,
		notified_msg_ids_json TEXT NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_pairings_recipient ON pairings(recipient_id);
	`
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, gcm: gcm}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) encrypt(plain string) ([]byte, error) {
	nonce := make([]byte, s.gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return s.gcm.Seal(nonce, nonce, []byte(plain), nil), nil
}

func (s *Store) decrypt(ciphertext []byte) (string, error) {
	ns := s.gcm.NonceSize()
	if len(ciphertext) < ns {
		return "", errors.New("ciphertext too short")
	}
	plain, err := s.gcm.Open(nil, ciphertext[:ns], ciphertext[ns:], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func (s *Store) UpsertPairing(p Pairing) error {
	encPass, err := s.encrypt(p.Password)
	if err != nil {
		return err
	}
	pinnedJSON, err := json.Marshal(p.PinnedChannels)
	if err != nil {
		return err
	}
	idsJSON, err := json.Marshal(p.NotifiedMsgIDs)
	if err != nil {
		return err
	}
	lastAt := p.LastNotifiedAt.UTC()
	if lastAt.IsZero() {
		lastAt = time.Now().UTC()
	}
	_, err = s.db.Exec(`
		INSERT INTO pairings (
			pair_token, recipient_id, soju_ws_url, username, password_enc,
			nick, pinned_channels_json, last_notified_at, notified_msg_ids_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(pair_token) DO UPDATE SET
			recipient_id = excluded.recipient_id,
			soju_ws_url = excluded.soju_ws_url,
			username = excluded.username,
			password_enc = excluded.password_enc,
			nick = excluded.nick,
			pinned_channels_json = excluded.pinned_channels_json,
			last_notified_at = excluded.last_notified_at,
			notified_msg_ids_json = excluded.notified_msg_ids_json
	`, p.PairToken, p.RecipientID, p.SojuWsURL, p.Username, encPass,
		p.Nick, string(pinnedJSON), lastAt.Format(time.RFC3339Nano), string(idsJSON))
	return err
}

func (s *Store) scanPairing(row *sql.Row) (*Pairing, error) {
	var p Pairing
	var encPass []byte
	var pinnedJSON, lastAtStr, idsJSON string
	err := row.Scan(
		&p.PairToken, &p.RecipientID, &p.SojuWsURL, &p.Username, &encPass,
		&p.Nick, &pinnedJSON, &lastAtStr, &idsJSON,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.Password, err = s.decrypt(encPass)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(pinnedJSON), &p.PinnedChannels)
	_ = json.Unmarshal([]byte(idsJSON), &p.NotifiedMsgIDs)
	p.LastNotifiedAt, _ = time.Parse(time.RFC3339Nano, lastAtStr)
	return &p, nil
}

func (s *Store) GetByToken(token string) (*Pairing, error) {
	row := s.db.QueryRow(`SELECT pair_token, recipient_id, soju_ws_url, username, password_enc, nick, pinned_channels_json, last_notified_at, notified_msg_ids_json FROM pairings WHERE pair_token = ?`, token)
	return s.scanPairing(row)
}

func (s *Store) GetByRecipientID(recipientID string) (*Pairing, error) {
	row := s.db.QueryRow(`SELECT pair_token, recipient_id, soju_ws_url, username, password_enc, nick, pinned_channels_json, last_notified_at, notified_msg_ids_json FROM pairings WHERE recipient_id = ? LIMIT 1`, recipientID)
	return s.scanPairing(row)
}

func (s *Store) UpdateNotifyCursor(pairToken string, lastAt time.Time, msgIDs []string) error {
	if len(msgIDs) > 200 {
		msgIDs = msgIDs[len(msgIDs)-200:]
	}
	idsJSON, err := json.Marshal(msgIDs)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE pairings SET last_notified_at = ?, notified_msg_ids_json = ? WHERE pair_token = ?`,
		lastAt.UTC().Format(time.RFC3339Nano), string(idsJSON), pairToken)
	return err
}
```

- [ ] **Step 5: Run test to verify it passes**

Run: `cd companion && go test -v ./internal/store/...`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add companion/go.mod companion/go.sum companion/internal/store/
git commit -m "feat(companion): add encrypted SQLite pairing store"
```

---

## Task 2: Go IRCv3 WebSocket Client for `soju`

**Files:**
- Create: `companion/internal/ircclient/parser.go`
- Create: `companion/internal/ircclient/client.go`
- Test: `companion/internal/ircclient/client_test.go`

**Interfaces:**
- Consumes: none
- Produces:
  - `type Message struct { Tags map[string]string; Prefix, Command string; Params []string }`
  - `func ParseLine(line string) Message`
  - `type ChatMessage struct { MsgID, Target, Sender, Text string; Time time.Time }`
  - `type Snapshot struct { Buffers []BufferSummary; Messages []ChatMessage }`
  - `type BufferSummary struct { Name string; Unread int; Mention bool; LastMessage string }`
  - `type Client interface { VerifyLogin(ctx context.Context, wsURL, username, password, nick string) error; FetchSnapshot(ctx context.Context, wsURL, username, password, nick string, targets []string, since time.Time) (*Snapshot, error) }`
  - `type WSClient struct{}` implementing `Client`

- [ ] **Step 1: Write the failing parser & mock `soju` WebSocket test**

Create `companion/internal/ircclient/client_test.go`:
```go
package ircclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestParseLineIRCv3(t *testing.T) {
	line := "@time=2026-12-10T10:00:00.000Z;msgid=abc123 :alice!u@h PRIVMSG #even :hello world"
	msg := ParseLine(line)
	if msg.Tags["msgid"] != "abc123" || msg.Tags["time"] != "2026-12-10T10:00:00.000Z" {
		t.Fatalf("unexpected tags: %+v", msg.Tags)
	}
	if msg.Prefix != "alice!u@h" || msg.Command != "PRIVMSG" {
		t.Fatalf("unexpected prefix/cmd: %+v", msg)
	}
	if len(msg.Params) != 2 || msg.Params[0] != "#even" || msg.Params[1] != "hello world" {
		t.Fatalf("unexpected params: %+v", msg.Params)
	}
}

func TestWSClientFetchSnapshot(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			for _, raw := range strings.Split(strings.TrimSpace(string(data)), "\r\n") {
				switch {
				case strings.HasPrefix(raw, "CAP LS"):
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju CAP * LS :sasl chathistory server-time message-tags"))
				case strings.HasPrefix(raw, "CAP REQ"):
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju CAP * ACK :sasl chathistory server-time message-tags"))
				case strings.HasPrefix(raw, "AUTHENTICATE PLAIN"):
					_ = conn.WriteMessage(websocket.TextMessage, []byte("AUTHENTICATE +"))
				case strings.HasPrefix(raw, "AUTHENTICATE "):
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju 903 alice :SASL authentication successful"))
				case strings.HasPrefix(raw, "CAP END"):
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju 001 alice :Welcome to soju"))
				case strings.HasPrefix(raw, "CHATHISTORY LATEST #even"):
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju BATCH +b1 chathistory #even"))
					_ = conn.WriteMessage(websocket.TextMessage, []byte("@time=2026-12-10T10:00:00.000Z;msgid=m1;batch=b1 :bob!u@h PRIVMSG #even :hi alice"))
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju BATCH -b1"))
				}
			}
		}
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	c := &WSClient{}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	snap, err := c.FetchSnapshot(ctx, wsURL, "alice", "secret", "alice", []string{"#even"}, time.Time{})
	if err != nil {
		t.Fatalf("FetchSnapshot: %v", err)
	}
	if len(snap.Messages) != 1 || snap.Messages[0].MsgID != "m1" || snap.Messages[0].Sender != "bob" || snap.Messages[0].Text != "hi alice" {
		t.Fatalf("unexpected messages: %+v", snap.Messages)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd companion && go test ./internal/ircclient/...`
Expected: FAIL with undefined `ParseLine`, `WSClient`.

- [ ] **Step 3: Implement `companion/internal/ircclient/parser.go` and `client.go`**

Create `companion/internal/ircclient/parser.go`:
```go
package ircclient

import "strings"

type Message struct {
	Tags    map[string]string
	Prefix  string
	Command string
	Params  []string
}

func unescapeTagValue(v string) string {
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		if v[i] == '\\' && i+1 < len(v) {
			i++
			switch v[i] {
			case ':':
				b.WriteByte(';')
			case 's':
				b.WriteByte(' ')
			case '\\':
				b.WriteByte('\\')
			case 'r':
				b.WriteByte('\r')
			case 'n':
				b.WriteByte('\n')
			default:
				b.WriteByte(v[i])
			}
		} else {
			b.WriteByte(v[i])
		}
	}
	return b.String()
}

func ParseLine(line string) Message {
	line = strings.TrimRight(line, "\r\n")
	msg := Message{Tags: map[string]string{}}
	if strings.HasPrefix(line, "@") {
		sp := strings.IndexByte(line, ' ')
		if sp == -1 {
			return msg
		}
		for _, pair := range strings.Split(line[1:sp], ";") {
			if pair == "" {
				continue
			}
			k, v, ok := strings.Cut(pair, "=")
			if ok {
				msg.Tags[k] = unescapeTagValue(v)
			} else {
				msg.Tags[k] = ""
			}
		}
		line = strings.TrimLeft(line[sp+1:], " ")
	}
	if strings.HasPrefix(line, ":") {
		sp := strings.IndexByte(line, ' ')
		if sp == -1 {
			return msg
		}
		msg.Prefix = line[1:sp]
		line = strings.TrimLeft(line[sp+1:], " ")
	}
	if line == "" {
		return msg
	}
	sp := strings.IndexByte(line, ' ')
	if sp == -1 {
		msg.Command = strings.ToUpper(line)
		return msg
	}
	msg.Command = strings.ToUpper(line[:sp])
	rest := strings.TrimLeft(line[sp+1:], " ")
	for rest != "" {
		if strings.HasPrefix(rest, ":") {
			msg.Params = append(msg.Params, rest[1:])
			break
		}
		idx := strings.IndexByte(rest, ' ')
		if idx == -1 {
			msg.Params = append(msg.Params, rest)
			break
		}
		msg.Params = append(msg.Params, rest[:idx])
		rest = strings.TrimLeft(rest[idx+1:], " ")
	}
	return msg
}

func PrefixNick(prefix string) string {
	if nick, _, ok := strings.Cut(prefix, "!"); ok {
		return nick
	}
	return prefix
}
```

Create `companion/internal/ircclient/client.go`:
```go
package ircclient

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

type ChatMessage struct {
	MsgID  string
	Target string
	Sender string
	Text   string
	Time   time.Time
}

type BufferSummary struct {
	Name        string
	Unread      int
	Mention     bool
	LastMessage string
}

type Snapshot struct {
	Buffers  []BufferSummary
	Messages []ChatMessage
}

type Client interface {
	VerifyLogin(ctx context.Context, wsURL, username, password, nick string) error
	FetchSnapshot(ctx context.Context, wsURL, username, password, nick string, targets []string, since time.Time) (*Snapshot, error)
}

type WSClient struct{}

func (c *WSClient) connectAndAuth(ctx context.Context, wsURL, username, password, nick string) (*websocket.Conn, error) {
	if nick == "" {
		nick = username
	}
	dialer := websocket.Dialer{Subprotocols: []string{"text.ircv3.net"}}
	conn, _, err := dialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		return nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	send := func(line string) error {
		return conn.WriteMessage(websocket.TextMessage, []byte(line+"\r\n"))
	}
	if err := send("CAP LS 302"); err != nil {
		conn.Close()
		return nil, err
	}
	if err := send("NICK " + nick); err != nil {
		conn.Close()
		return nil, err
	}
	if err := send(fmt.Sprintf("USER %s 0 * :%s", username, username)); err != nil {
		conn.Close()
		return nil, err
	}

	saslPayload := base64.StdEncoding.EncodeToString([]byte("\x00" + username + "\x00" + password))
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			conn.Close()
			return nil, err
		}
		for _, raw := range strings.Split(string(data), "\n") {
			raw = strings.TrimSpace(raw)
			if raw == "" {
				continue
			}
			m := ParseLine(raw)
			switch m.Command {
			case "PING":
				if len(m.Params) > 0 {
					_ = send("PONG :" + m.Params[0])
				}
			case "CAP":
				if len(m.Params) >= 2 && m.Params[1] == "LS" {
					_ = send("CAP REQ :sasl chathistory server-time message-tags")
				} else if len(m.Params) >= 2 && m.Params[1] == "ACK" {
					_ = send("AUTHENTICATE PLAIN")
				}
			case "AUTHENTICATE":
				if len(m.Params) > 0 && m.Params[0] == "+" {
					_ = send("AUTHENTICATE " + saslPayload)
				}
			case "903":
				_ = send("CAP END")
			case "904", "905", "464":
				conn.Close()
				return nil, errors.New("soju SASL authentication failed")
			case "001":
				return conn, nil
			}
		}
	}
}

func (c *WSClient) VerifyLogin(ctx context.Context, wsURL, username, password, nick string) error {
	conn, err := c.connectAndAuth(ctx, wsURL, username, password, nick)
	if err != nil {
		return err
	}
	_ = conn.WriteMessage(websocket.TextMessage, []byte("QUIT :verified\r\n"))
	return conn.Close()
}

func (c *WSClient) FetchSnapshot(ctx context.Context, wsURL, username, password, nick string, targets []string, since time.Time) (*Snapshot, error) {
	conn, err := c.connectAndAuth(ctx, wsURL, username, password, nick)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	snap := &Snapshot{}
	for _, target := range targets {
		target = strings.TrimSpace(target)
		if target == "" {
			continue
		}
		var cmd string
		if since.IsZero() {
			cmd = fmt.Sprintf("CHATHISTORY LATEST %s * 5\r\n", target)
		} else {
			cmd = fmt.Sprintf("CHATHISTORY AFTER %s timestamp=%s 20\r\n", target, since.UTC().Format("2006-01-02T15:04:05.000Z"))
		}
		if err := conn.WriteMessage(websocket.TextMessage, []byte(cmd)); err != nil {
			return nil, err
		}
		var batchID string
		var targetMsgs []ChatMessage
		done := false
		for !done {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return nil, err
			}
			for _, raw := range strings.Split(string(data), "\n") {
				raw = strings.TrimSpace(raw)
				if raw == "" {
					continue
				}
				m := ParseLine(raw)
				switch m.Command {
				case "PING":
					if len(m.Params) > 0 {
						_ = conn.WriteMessage(websocket.TextMessage, []byte("PONG :"+m.Params[0]+"\r\n"))
					}
				case "BATCH":
					if len(m.Params) > 0 && strings.HasPrefix(m.Params[0], "+") {
						batchID = m.Params[0][1:]
					} else if len(m.Params) > 0 && strings.HasPrefix(m.Params[0], "-") && m.Params[0][1:] == batchID {
						done = true
					}
				case "PRIVMSG":
					if len(m.Params) >= 2 {
						ts, _ := time.Parse(time.RFC3339Nano, m.Tags["time"])
						cm := ChatMessage{
							MsgID:  m.Tags["msgid"],
							Target: m.Params[0],
							Sender: PrefixNick(m.Prefix),
							Text:   m.Params[1],
							Time:   ts,
						}
						targetMsgs = append(targetMsgs, cm)
						snap.Messages = append(snap.Messages, cm)
					}
				case "FAIL":
					done = true
				}
			}
		}
		summary := BufferSummary{Name: target, Unread: len(targetMsgs)}
		if len(targetMsgs) > 0 {
			last := targetMsgs[len(targetMsgs)-1]
			summary.LastMessage = fmt.Sprintf("<%s> %s", last.Sender, last.Text)
		}
		snap.Buffers = append(snap.Buffers, summary)
	}
	_ = conn.WriteMessage(websocket.TextMessage, []byte("QUIT :done\r\n"))
	return snap, nil
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `cd companion && go test -v ./internal/ircclient/...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add companion/internal/ircclient/
git commit -m "feat(companion): add IRCv3 WebSocket client for soju"
```

---

## Task 3: Widget Formatter & Notification Detector

**Files:**
- Create: `companion/internal/widget/widget.go`
- Test: `companion/internal/widget/widget_test.go`
- Create: `companion/internal/notify/notify.go`
- Test: `companion/internal/notify/notify_test.go`

**Interfaces:**
- Consumes: `ircclient.Snapshot`, `ircclient.ChatMessage`
- Produces:
  - `type Payload struct { Header, Summary, Channels, Latest string }`
  - `func Build(snap *ircclient.Snapshot) Payload`
  - `func TruncateUTF8(s string, maxBytes int) string`
  - `type Item struct { ID, Title, Body string; Timestamp time.Time }`
  - `func Detect(nick string, msgs []ircclient.ChatMessage, seenIDs []string) ([]Item, []string, time.Time)`

- [ ] **Step 1: Write failing tests for widget formatter and notify detector**

Create `companion/internal/widget/widget_test.go`:
```go
package widget

import (
	"strings"
	"testing"

	"soju-evenhub/internal/ircclient"
)

func TestTruncateUTF8PreservesRunes(t *testing.T) {
	s := strings.Repeat("🔥", 200) // 800 bytes
	out := TruncateUTF8(s, MaxContainerBytes)
	if len(out) > MaxContainerBytes {
		t.Fatalf("exceeded byte limit: %d", len(out))
	}
	if !strings.HasSuffix(out, "...") {
		t.Fatalf("expected ellipsis suffix: %q", out[len(out)-6:])
	}
}

func TestBuildWidgetPayload(t *testing.T) {
	snap := &ircclient.Snapshot{
		Buffers: []ircclient.BufferSummary{
			{Name: "#even", Unread: 2, Mention: true, LastMessage: "<alice> build is green"},
			{Name: "#ops", Unread: 1, LastMessage: "<bob> deploy done"},
		},
		Messages: []ircclient.ChatMessage{
			{Target: "#even", Sender: "alice", Text: "build is green"},
			{Target: "#ops", Sender: "bob", Text: "deploy done"},
		},
	}
	p := Build(snap)
	if p.Header != "IRC · 3 unread" {
		t.Fatalf("unexpected header: %q", p.Header)
	}
	if !strings.Contains(p.Summary, "#even") || !strings.Contains(p.Channels, "[2*] #even") {
		t.Fatalf("unexpected payload: %+v", p)
	}
}
```

Create `companion/internal/notify/notify_test.go`:
```go
package notify

import (
	"testing"
	"time"

	"soju-evenhub/internal/ircclient"
)

func TestDetectMentionsAndDMsAndDedup(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	msgs := []ircclient.ChatMessage{
		{MsgID: "m1", Target: "#even", Sender: "bob", Text: "hey alice check this", Time: t0},
		{MsgID: "m2", Target: "#even", Sender: "alice", Text: "alice talking to self", Time: t0.Add(time.Second)},
		{MsgID: "m3", Target: "#even", Sender: "carol", Text: "malice is not a mention", Time: t0.Add(2 * time.Second)},
		{MsgID: "m4", Target: "alice", Sender: "dave", Text: "secret dm", Time: t0.Add(3 * time.Second)},
		{MsgID: "m1", Target: "#even", Sender: "bob", Text: "duplicate", Time: t0},
	}

	items, seen, latest := Detect("alice", msgs, []string{"old1"})
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %d: %+v", len(items), items)
	}
	if items[0].ID != "m1" || items[1].ID != "m4" {
		t.Fatalf("unexpected item IDs: %+v", items)
	}
	if !latest.Equal(t0.Add(3 * time.Second)) {
		t.Fatalf("unexpected latest time: %v", latest)
	}
	if len(seen) < 3 {
		t.Fatalf("expected seen IDs updated: %+v", seen)
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd companion && go test ./internal/widget/... ./internal/notify/...`
Expected: FAIL with undefined packages/functions.

- [ ] **Step 3: Implement `widget.go` and `notify.go`**

Create `companion/internal/widget/widget.go`:
```go
package widget

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"soju-evenhub/internal/ircclient"
)

const MaxContainerBytes = 512

type Payload struct {
	Header   string `json:"header"`
	Summary  string `json:"summary"`
	Channels string `json:"channels"`
	Latest   string `json:"latest"`
}

func TruncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	if maxBytes <= 3 {
		return s[:maxBytes]
	}
	limit := maxBytes - 3
	i := 0
	for i < len(s) {
		_, size := utf8.DecodeRuneInString(s[i:])
		if i+size > limit {
			break
		}
		i += size
	}
	return s[:i] + "..."
}

func Build(snap *ircclient.Snapshot) Payload {
	if snap == nil || (len(snap.Buffers) == 0 && len(snap.Messages) == 0) {
		return Payload{
			Header:   "IRC · 0 unread",
			Summary:  "No recent messages",
			Channels: "No pinned channels",
			Latest:   "",
		}
	}
	totalUnread := 0
	var chanParts []string
	for _, b := range snap.Buffers {
		totalUnread += b.Unread
		if b.Unread > 0 && b.Mention {
			chanParts = append(chanParts, fmt.Sprintf("[%d*] %s", b.Unread, b.Name))
		} else if b.Unread > 0 {
			chanParts = append(chanParts, fmt.Sprintf("[%d] %s", b.Unread, b.Name))
		} else {
			chanParts = append(chanParts, b.Name)
		}
	}
	var latestLines []string
	start := 0
	if len(snap.Messages) > 5 {
		start = len(snap.Messages) - 5
	}
	for _, m := range snap.Messages[start:] {
		latestLines = append(latestLines, fmt.Sprintf("%s <%s> %s", m.Target, m.Sender, m.Text))
	}
	summary := "No recent messages"
	if len(latestLines) > 0 {
		summary = latestLines[len(latestLines)-1]
	}
	return Payload{
		Header:   TruncateUTF8(fmt.Sprintf("IRC · %d unread", totalUnread), MaxContainerBytes),
		Summary:  TruncateUTF8(summary, MaxContainerBytes),
		Channels: TruncateUTF8(strings.Join(chanParts, "  "), MaxContainerBytes),
		Latest:   TruncateUTF8(strings.Join(latestLines, "\n"), MaxContainerBytes),
	}
}
```

Create `companion/internal/notify/notify.go`:
```go
package notify

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"time"

	"soju-evenhub/internal/ircclient"
)

type Item struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	Timestamp time.Time `json:"timestamp"`
}

func msgKey(m ircclient.ChatMessage) string {
	if m.MsgID != "" {
		return m.MsgID
	}
	h := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%s", m.Time.UTC().Format(time.RFC3339Nano), m.Sender, m.Target, m.Text)))
	return hex.EncodeToString(h[:8])
}

func Detect(nick string, msgs []ircclient.ChatMessage, seenIDs []string) ([]Item, []string, time.Time) {
	seen := make(map[string]struct{}, len(seenIDs))
	updatedSeen := append([]string(nil), seenIDs...)
	for _, id := range seenIDs {
		seen[id] = struct{}{}
	}
	mentionRe := regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(nick) + `\b`)

	var items []Item
	var latest time.Time
	for _, m := range msgs {
		if m.Time.After(latest) {
			latest = m.Time
		}
		if strings.EqualFold(m.Sender, nick) {
			continue
		}
		isDM := strings.EqualFold(m.Target, nick)
		isMention := mentionRe.MatchString(m.Text)
		if !isDM && !isMention {
			continue
		}
		id := msgKey(m)
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		updatedSeen = append(updatedSeen, id)
		title := fmt.Sprintf("%s · %s", m.Target, m.Sender)
		if isDM {
			title = fmt.Sprintf("DM · %s", m.Sender)
		}
		items = append(items, Item{
			ID:        id,
			Title:     title,
			Body:      m.Text,
			Timestamp: m.Time,
		})
	}
	if len(updatedSeen) > 200 {
		updatedSeen = updatedSeen[len(updatedSeen)-200:]
	}
	return items, updatedSeen, latest
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `cd companion && go test -v ./internal/widget/... ./internal/notify/...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add companion/internal/widget/ companion/internal/notify/
git commit -m "feat(companion): add widget formatter and mention/DM notification detector"
```

---

## Task 4: PCM→WAV Encoder & OpenAI-Compatible STT Transcriber

**Files:**
- Create: `companion/internal/stt/wav.go`
- Create: `companion/internal/stt/transcriber.go`
- Test: `companion/internal/stt/stt_test.go`

**Interfaces:**
- Consumes: none
- Produces:
  - `const MaxAudioBytes = 5 * 1024 * 1024`
  - `func WrapPCM16kMonoWAV(pcm []byte) []byte`
  - `type Transcriber interface { Transcribe(ctx context.Context, audio []byte, contentType string) (string, error) }`
  - `func NewOpenAICompatTranscriber(apiURL, apiKey, model string) *OpenAICompatTranscriber`

- [ ] **Step 1: Write failing WAV & Transcriber tests**

Create `companion/internal/stt/stt_test.go`:
```go
package stt

import (
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWrapPCM16kMonoWAV(t *testing.T) {
	pcm := make([]byte, 3200) // 100ms @ 16kHz 16-bit mono
	wav := WrapPCM16kMonoWAV(pcm)
	if len(wav) != 44+len(pcm) {
		t.Fatalf("unexpected wav length: %d", len(wav))
	}
	if string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		t.Fatalf("invalid RIFF/WAVE header")
	}
	if sr := binary.LittleEndian.Uint32(wav[24:28]); sr != 16000 {
		t.Fatalf("expected 16000Hz, got %d", sr)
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
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd companion && go test ./internal/stt/...`
Expected: FAIL.

- [ ] **Step 3: Implement `wav.go` and `transcriber.go`**

Create `companion/internal/stt/wav.go`:
```go
package stt

import "encoding/binary"

const MaxAudioBytes = 5 * 1024 * 1024

func WrapPCM16kMonoWAV(pcm []byte) []byte {
	const (
		sampleRate    = 16000
		numChannels   = 1
		bitsPerSample = 16
	)
	byteRate := sampleRate * numChannels * bitsPerSample / 8
	blockAlign := numChannels * bitsPerSample / 8
	dataSize := len(pcm)

	out := make([]byte, 44+dataSize)
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], uint32(36+dataSize))
	copy(out[8:12], "WAVE")
	copy(out[12:16], "fmt ")
	binary.LittleEndian.PutUint32(out[16:20], 16)
	binary.LittleEndian.PutUint16(out[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(out[22:24], numChannels)
	binary.LittleEndian.PutUint32(out[24:28], sampleRate)
	binary.LittleEndian.PutUint32(out[28:32], uint32(byteRate))
	binary.LittleEndian.PutUint16(out[32:34], uint16(blockAlign))
	binary.LittleEndian.PutUint16(out[34:36], bitsPerSample)
	copy(out[36:40], "data")
	binary.LittleEndian.PutUint32(out[40:44], uint32(dataSize))
	copy(out[44:], pcm)
	return out
}
```

Create `companion/internal/stt/transcriber.go`:
```go
package stt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

type Transcriber interface {
	Transcribe(ctx context.Context, audio []byte, contentType string) (string, error)
}

type OpenAICompatTranscriber struct {
	APIURL string
	APIKey string
	Model  string
	HTTP   *http.Client
}

func NewOpenAICompatTranscriber(apiURL, apiKey, model string) *OpenAICompatTranscriber {
	if model == "" {
		model = "whisper-1"
	}
	return &OpenAICompatTranscriber{
		APIURL: apiURL,
		APIKey: apiKey,
		Model:  model,
		HTTP:   &http.Client{Timeout: 15 * time.Second},
	}
}

func (t *OpenAICompatTranscriber) Transcribe(ctx context.Context, audio []byte, contentType string) (string, error) {
	if t.APIURL == "" {
		return "", errors.New("STT_API_URL is not configured")
	}
	if len(audio) == 0 {
		return "", errors.New("empty audio")
	}
	if len(audio) > MaxAudioBytes {
		return "", fmt.Errorf("audio exceeds %d bytes", MaxAudioBytes)
	}
	wav := audio
	if !strings.Contains(contentType, "wav") && (len(audio) < 4 || string(audio[:4]) != "RIFF") {
		wav = WrapPCM16kMonoWAV(audio)
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", "speech.wav")
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(wav); err != nil {
		return "", err
	}
	if err := mw.WriteField("model", t.Model); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.APIURL, &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if t.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+t.APIKey)
	}

	resp, err := t.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("stt upstream %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", err
	}
	return strings.TrimSpace(parsed.Text), nil
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `cd companion && go test -v ./internal/stt/...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add companion/internal/stt/
git commit -m "feat(companion): add PCM-to-WAV encoder and OpenAI-compatible STT transcriber"
```

---

## Task 5: Companion HTTP API & `soju-evenhub` Main Entrypoint

**Files:**
- Create: `companion/internal/httpapi/server.go`
- Test: `companion/internal/httpapi/server_test.go`
- Create: `companion/cmd/soju-evenhub/main.go`

**Interfaces:**
- Consumes: `store.Store`, `ircclient.Client`, `widget.Build`, `notify.Detect`, `stt.Transcriber`
- Produces:
  - `func NewServer(st *store.Store, irc ircclient.Client, tr stt.Transcriber, allowedOrigins string) http.Handler`
  - Endpoints: `POST /api/pair`, `GET /api/widget`, `POST /api/notify`, `POST /api/stt`, `GET /healthz`

- [ ] **Step 1: Write failing HTTP API integration test**

Create `companion/internal/httpapi/server_test.go`:
```go
package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"soju-evenhub/internal/ircclient"
	"soju-evenhub/internal/store"
)

type fakeIRC struct {
	snap *ircclient.Snapshot
}

func (f *fakeIRC) VerifyLogin(ctx context.Context, wsURL, username, password, nick string) error {
	return nil
}
func (f *fakeIRC) FetchSnapshot(ctx context.Context, wsURL, username, password, nick string, targets []string, since time.Time) (*ircclient.Snapshot, error) {
	return f.snap, nil
}

type fakeSTT struct{ text string }

func (f *fakeSTT) Transcribe(ctx context.Context, audio []byte, contentType string) (string, error) {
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
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd companion && go test ./internal/httpapi/...`
Expected: FAIL.

- [ ] **Step 3: Implement `companion/internal/httpapi/server.go` and `companion/cmd/soju-evenhub/main.go`**

Create `companion/internal/httpapi/server.go`:
```go
package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"soju-evenhub/internal/ircclient"
	"soju-evenhub/internal/notify"
	"soju-evenhub/internal/store"
	"soju-evenhub/internal/stt"
	"soju-evenhub/internal/widget"
)

type cachedWidget struct {
	payload widget.Payload
	expires time.Time
}

type server struct {
	st             *store.Store
	irc            ircclient.Client
	tr             stt.Transcriber
	allowedOrigins string
	mu             sync.Mutex
	widgetCache    map[string]cachedWidget
}

func NewServer(st *store.Store, irc ircclient.Client, tr stt.Transcriber, allowedOrigins string) http.Handler {
	s := &server{
		st:             st,
		irc:            irc,
		tr:             tr,
		allowedOrigins: allowedOrigins,
		widgetCache:    map[string]cachedWidget{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("POST /api/pair", s.handlePair)
	mux.HandleFunc("GET /api/widget", s.handleWidget)
	mux.HandleFunc("POST /api/notify", s.handleNotify)
	mux.HandleFunc("POST /api/stt", s.handleSTT)
	return s.corsMiddleware(mux)
}

func (s *server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := s.allowedOrigins
		if origin == "" {
			origin = "*"
		}
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-EvenHub-Recipient-Id, X-EvenHub-Plugin-Version")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func randomToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *server) resolvePairing(r *http.Request) (*store.Pairing, error) {
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		return s.st.GetByToken(strings.TrimPrefix(auth, "Bearer "))
	}
	if tok := r.URL.Query().Get("token"); tok != "" {
		return s.st.GetByToken(tok)
	}
	if recip := r.Header.Get("X-EvenHub-Recipient-Id"); recip != "" {
		return s.st.GetByRecipientID(recip)
	}
	return nil, store.ErrNotFound
}

func (s *server) handlePair(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PairToken      string   `json:"pairToken"`
		RecipientID    string   `json:"recipientId"`
		SojuWsURL      string   `json:"sojuWsUrl"`
		Username       string   `json:"username"`
		Password       string   `json:"password"`
		Nick           string   `json:"nick"`
		PinnedChannels []string `json:"pinnedChannels"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if req.SojuWsURL == "" || req.Username == "" || req.Password == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sojuWsUrl, username, and password are required"})
		return
	}
	if req.Nick == "" {
		req.Nick = req.Username
	}
	if err := s.irc.VerifyLogin(r.Context(), req.SojuWsURL, req.Username, req.Password, req.Nick); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
		return
	}
	token := req.PairToken
	if token == "" {
		token = randomToken()
	}
	p := store.Pairing{
		PairToken:      token,
		RecipientID:    req.RecipientID,
		SojuWsURL:      req.SojuWsURL,
		Username:       req.Username,
		Password:       req.Password,
		Nick:           req.Nick,
		PinnedChannels: req.PinnedChannels,
		LastNotifiedAt: time.Now().UTC().Add(-5 * time.Minute),
	}
	if err := s.st.UpsertPairing(p); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"pairToken": token})
}

func (s *server) handleWidget(w http.ResponseWriter, r *http.Request) {
	p, err := s.resolvePairing(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unpaired"})
		return
	}
	s.mu.Lock()
	if c, ok := s.widgetCache[p.PairToken]; ok && time.Now().Before(c.expires) {
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, c.payload)
		return
	}
	s.mu.Unlock()

	snap, err := s.irc.FetchSnapshot(r.Context(), p.SojuWsURL, p.Username, p.Password, p.Nick, p.PinnedChannels, time.Time{})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	payload := widget.Build(snap)
	s.mu.Lock()
	s.widgetCache[p.PairToken] = cachedWidget{payload: payload, expires: time.Now().Add(30 * time.Second)}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, payload)
}

func (s *server) handleNotify(w http.ResponseWriter, r *http.Request) {
	p, err := s.resolvePairing(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unpaired"})
		return
	}
	snap, err := s.irc.FetchSnapshot(r.Context(), p.SojuWsURL, p.Username, p.Password, p.Nick, p.PinnedChannels, p.LastNotifiedAt)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	items, seen, latest := notify.Detect(p.Nick, snap.Messages, p.NotifiedMsgIDs)
	if !latest.IsZero() {
		_ = s.st.UpdateNotifyCursor(p.PairToken, latest, seen)
	}
	writeJSON(w, http.StatusOK, map[string]any{"notifications": items})
}

func (s *server) handleSTT(w http.ResponseWriter, r *http.Request) {
	if _, err := s.resolvePairing(r); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	audio, err := io.ReadAll(io.LimitReader(r.Body, stt.MaxAudioBytes+1))
	if err != nil || len(audio) > stt.MaxAudioBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "audio too large"})
		return
	}
	text, err := s.tr.Transcribe(r.Context(), audio, r.Header.Get("Content-Type"))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": text})
}
```

Create `companion/cmd/soju-evenhub/main.go`:
```go
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"net/http"
	"os"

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

	log.Printf("soju-evenhub listening on %s", listenAddr)
	if err := http.ListenAndServe(listenAddr, handler); err != nil {
		log.Fatal(err)
	}
}
```

- [ ] **Step 4: Run all Go tests and build binary**

Run: `cd companion && go test -v ./... && go build ./cmd/soju-evenhub`
Expected: All tests PASS and `soju-evenhub` binary compiles cleanly. Remove temporary binary `rm -f companion/soju-evenhub`.

- [ ] **Step 5: Commit**

```bash
git add companion/internal/httpapi/ companion/cmd/soju-evenhub/
git commit -m "feat(companion): add HTTP API and soju-evenhub entrypoint"
```

---

## Task 6: Plugin Scaffold, Even Hub Manifest & Dashboard Widget Bundle

**Files:**
- Create: `.gitignore`
- Create: `plugin/package.json`
- Create: `plugin/tsconfig.json`
- Create: `plugin/vite.config.ts`
- Create: `plugin/app.json`
- Create: `plugin/index.html`
- Create: `plugin/public/widget/layout.json`
- Create: `plugin/public/widget/manifest.json`
- Create: `plugin/public/widget/fixture.json`
- Create: `plugin/public/widget/icon.png`
- Test: `plugin/src/widget.test.ts`

**Interfaces:**
- Consumes: none
- Produces: Validated Vite + Vitest TypeScript project and Even Hub Widget bundle (`public/widget/*`)

- [ ] **Step 1: Create `.gitignore`, `plugin/package.json`, `tsconfig.json`, `vite.config.ts`, `app.json`, `index.html`, and widget files**

Create `.gitignore`:
```gitignore
node_modules/
dist/
*.ehpk
*.db
companion/soju-evenhub
```

Create `plugin/package.json`:
```json
{
  "name": "soju-evenhub-plugin",
  "version": "0.1.0",
  "private": true,
  "type": "module",
  "scripts": {
    "dev": "vite",
    "build": "tsc --noEmit && vite build",
    "test": "vitest run"
  },
  "dependencies": {
    "@evenrealities/even_hub_sdk": "^0.0.16",
    "@evenrealities/pretext": "^0.1.0"
  },
  "devDependencies": {
    "typescript": "^5.8.0",
    "vite": "^6.2.0",
    "vitest": "^3.1.0"
  }
}
```

Create `plugin/tsconfig.json`:
```json
{
  "compilerOptions": {
    "target": "ES2022",
    "module": "ESNext",
    "moduleResolution": "Bundler",
    "strict": true,
    "esModuleInterop": true,
    "skipLibCheck": true,
    "noEmit": true,
    "lib": ["ES2022", "DOM"]
  },
  "include": ["src"]
}
```

Create `plugin/vite.config.ts`:
```ts
import { defineConfig } from 'vite';

export default defineConfig({
  base: './',
  build: {
    outDir: 'dist',
    emptyOutDir: true,
  },
  test: {
    environment: 'node',
  },
});
```

Create `plugin/app.json`:
```json
{
  "package_id": "com.evenrealities.sojuirc",
  "edition": "202601",
  "name": "Soju IRC",
  "version": "0.1.0",
  "min_app_version": "2.5.0",
  "min_sdk_version": "0.0.16",
  "tagline": "IRC client for soju bouncers",
  "description": "Read and reply to IRC channels and DMs via your soju bouncer with hold-to-speak and a Dashboard Widget.",
  "author": "soju-evenhub",
  "entrypoint": "index.html",
  "permissions": {
    "network": ["https://*", "wss://*"],
    "g2-microphone": true,
    "phone-microphone": true
  }
}
```

Create `plugin/index.html`:
```html
<!doctype html>
<html lang="en">
  <head>
    <meta charset="UTF-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1.0" />
    <title>Soju IRC Settings</title>
    <style>
      body { font-family: system-ui, sans-serif; background: #111; color: #eee; margin: 0; padding: 16px; }
      h1 { font-size: 1.2rem; margin-top: 0; }
      label { display: block; margin-top: 12px; font-size: 0.9rem; color: #bbb; }
      input, select { width: 100%; box-sizing: border-box; padding: 10px; margin-top: 4px; background: #222; color: #fff; border: 1px solid #444; border-radius: 6px; }
      button { margin-top: 16px; width: 100%; padding: 12px; background: #2d7d46; color: #fff; border: none; border-radius: 6px; font-size: 1rem; font-weight: 600; }
      #status { margin-top: 12px; font-size: 0.85rem; color: #9fd; }
    </style>
  </head>
  <body>
    <h1>Soju IRC — Even G2</h1>
    <form id="settings-form">
      <label>soju WebSocket URL<input id="sojuWsUrl" type="url" placeholder="wss://irc.example.com/ws" required /></label>
      <label>IRC Username<input id="username" type="text" required /></label>
      <label>IRC Password<input id="password" type="password" required /></label>
      <label>Highlight Nick<input id="nick" type="text" placeholder="defaults to username" /></label>
      <label>Companion HTTPS URL<input id="companionUrl" type="url" placeholder="https://irc.example.com" required /></label>
      <label>Pinned Widget Channels<input id="pinnedChannels" type="text" placeholder="#even, #ops" /></label>
      <label>Microphone Source
        <select id="micSource">
          <option value="glasses">Glasses Mic (G2)</option>
          <option value="phone">Phone Mic</option>
        </select>
      </label>
      <label>Voice Send Mode
        <select id="voiceSendMode">
          <option value="confirm">Preview &amp; Confirm (Default)</option>
          <option value="instant">Instant Send</option>
        </select>
      </label>
      <button type="submit">Save &amp; Connect</button>
    </form>
    <div id="status">Ready</div>
    <script type="module" src="/src/main.ts"></script>
  </body>
</html>
```

Create `plugin/public/widget/layout.json`:
```json
{
  "card": {
    "containerTotalNum": 2,
    "textObject": [
      { "containerID": 1, "containerName": "header", "xPosition": 16, "yPosition": 12, "width": 320, "height": 36, "content": "" },
      { "containerID": 2, "containerName": "summary", "xPosition": 16, "yPosition": 56, "width": 320, "height": 216, "content": "" }
    ],
    "imageObject": []
  },
  "expanded": {
    "containerTotalNum": 3,
    "textObject": [
      { "containerID": 1, "containerName": "header", "xPosition": 24, "yPosition": 12, "width": 528, "height": 36, "content": "" },
      { "containerID": 2, "containerName": "channels", "xPosition": 24, "yPosition": 56, "width": 528, "height": 48, "content": "" },
      { "containerID": 3, "containerName": "latest", "xPosition": 24, "yPosition": 112, "width": 528, "height": 164, "content": "" }
    ],
    "imageObject": []
  }
}
```

Create `plugin/public/widget/manifest.json`:
```json
{
  "layout": "layout.json",
  "icon": "icon.png",
  "config": {},
  "interval": { "seconds": 60 },
  "data": {
    "interval": 60,
    "endpoint": "https://irc.example.com/api/widget",
    "request": {
      "method": "GET",
      "url": "https://irc.example.com/api/widget"
    },
    "responseMap": {
      "header": "$.header",
      "summary": "$.summary",
      "channels": "$.channels",
      "latest": "$.latest"
    }
  },
  "notify": {
    "endpoint": "https://irc.example.com/api/notify"
  },
  "defaultData": {
    "config": {},
    "response": {
      "header": "IRC",
      "summary": "Open plugin to pair",
      "channels": "",
      "latest": ""
    }
  }
}
```

Create `plugin/public/widget/fixture.json`:
```json
{
  "config": {},
  "response": {
    "header": "IRC · 2 unread",
    "summary": "#even <alice> build is green",
    "channels": "[2*] #even  #general",
    "latest": "#even <alice> build is green\n#general <bob> ready"
  }
}
```

Generate a 24×24 monochrome PNG at `plugin/public/widget/icon.png`:
```bash
python3 -c "
import struct, zlib
w, h = 24, 24
raw = b''.join(b'\x00' + bytes([255 if (4<=x<20 and 6<=y<18 and not (6<=x<18 and 8<=y<16)) else 0 for x in range(w)]) for y in range(h))
def chunk(t, d): return struct.pack('>I', len(d)) + t + d + struct.pack('>I', zlib.crc32(t+d) & 0xffffffff)
png = b'\x89PNG\r\n\x1a\n' + chunk(b'IHDR', struct.pack('>IIBBBBB', w, h, 8, 0, 0, 0, 0)) + chunk(b'IDAT', zlib.compress(raw)) + chunk(b'IEND', b'')
open('plugin/public/widget/icon.png', 'wb').write(png)
"
```

- [ ] **Step 2: Install npm dependencies in `plugin/`**

Run: `cd plugin && npm install`
Expected: dependencies install cleanly. (If `@evenrealities/pretext` has a different latest version, install `@evenrealities/pretext@latest`.)

- [ ] **Step 3: Write widget bundle validation test**

Create `plugin/src/widget.test.ts`:
```ts
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';

describe('Dashboard Widget bundle constraints', () => {
  const widgetDir = resolve(__dirname, '../public/widget');
  const manifest = JSON.parse(readFileSync(resolve(widgetDir, 'manifest.json'), 'utf8'));
  const layout = JSON.parse(readFileSync(resolve(widgetDir, 'layout.json'), 'utf8'));

  it('enforces interval >= 60 and <= 32 UTF-8 byte defaultData strings', () => {
    expect(manifest.data.interval).toBeGreaterThanOrEqual(60);
    const enc = new TextEncoder();
    for (const [k, v] of Object.entries(manifest.defaultData.response)) {
      expect(enc.encode(String(v)).length, `defaultData.${k}`).toBeLessThanOrEqual(32);
    }
  });

  it('fits card within 352x288 and expanded within 576x288', () => {
    expect(layout.card.containerTotalNum).toBe(layout.card.textObject.length + layout.card.imageObject.length);
    for (const c of layout.card.textObject) {
      expect(c.xPosition + c.width).toBeLessThanOrEqual(352);
      expect(c.yPosition + c.height).toBeLessThanOrEqual(288);
    }
    expect(layout.expanded.containerTotalNum).toBe(layout.expanded.textObject.length + layout.expanded.imageObject.length);
    for (const c of layout.expanded.textObject) {
      expect(c.xPosition + c.width).toBeLessThanOrEqual(576);
      expect(c.yPosition + c.height).toBeLessThanOrEqual(288);
    }
  });
});
```

- [ ] **Step 4: Run Vitest**

Run: `cd plugin && npm test`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add .gitignore plugin/package.json plugin/package-lock.json plugin/tsconfig.json plugin/vite.config.ts plugin/app.json plugin/index.html plugin/public/widget/ plugin/src/widget.test.ts
git commit -m "feat(plugin): scaffold Vite project, app.json, and Dashboard Widget bundle"
```

---

## Task 7: Plugin IRCv3 WebSocket Client & Buffer Store

**Files:**
- Create: `plugin/src/irc/parser.ts`
- Test: `plugin/src/irc/parser.test.ts`
- Create: `plugin/src/irc/store.ts`
- Test: `plugin/src/irc/store.test.ts`
- Create: `plugin/src/irc/client.ts`
- Test: `plugin/src/irc/client.test.ts`

**Interfaces:**
- Consumes: none
- Produces:
  - `export interface IrcMessage { tags: Record<string, string>; prefix: string; command: string; params: string[] }`
  - `export function parseIrcLine(line: string): IrcMessage`
  - `export interface ChatEntry { id: string; sender: string; text: string; time: string }`
  - `export interface BufferState { name: string; unread: number; mention: boolean; messages: ChatEntry[] }`
  - `export class IrcStore { addMessage(target: string, entry: ChatEntry, selfNick: string, activeTarget: string | null): void; prependHistory(target: string, entries: ChatEntry[]): void; markRead(target: string): void; getSortedBuffers(): BufferState[]; getBuffer(name: string): BufferState | undefined }`
  - `export class SojuClient { connect(cfg: { wsUrl: string; username: string; password: string; nick: string }): void; disconnect(): void; sendPrivmsg(target: string, text: string): void; requestLatestHistory(target: string, limit?: number): void; requestOlderHistory(target: string, beforeTime: string, limit?: number): void; markRead(target: string): void; onStateChange(cb: () => void): () => void; readonly store: IrcStore; get status(): 'disconnected' | 'connecting' | 'connected' | 'reconnecting' }`

- [ ] **Step 1: Write failing tests for parser, store, and client**

Create `plugin/src/irc/parser.test.ts`:
```ts
import { describe, expect, it } from 'vitest';
import { parseIrcLine, prefixNick } from './parser';

describe('parseIrcLine', () => {
  it('parses IRCv3 tags, prefix, command, and trailing params', () => {
    const m = parseIrcLine('@time=2026-12-10T10:00:00Z;msgid=x1 :alice!u@h PRIVMSG #even :hello\\sworld');
    expect(m.tags.msgid).toBe('x1');
    expect(prefixNick(m.prefix)).toBe('alice');
    expect(m.command).toBe('PRIVMSG');
    expect(m.params).toEqual(['#even', 'hello\\sworld']);
  });
});
```

Create `plugin/src/irc/store.test.ts`:
```ts
import { describe, expect, it } from 'vitest';
import { IrcStore } from './store';

describe('IrcStore', () => {
  it('sorts mentions first, then unreads, then alphabetical, and caps at 200 messages', () => {
    const st = new IrcStore();
    st.addMessage('#zeta', { id: '1', sender: 'bob', text: 'hi', time: '2026-12-10T10:00:00Z' }, 'alice', null);
    st.addMessage('#ops', { id: '2', sender: 'carol', text: 'ping alice!', time: '2026-12-10T10:01:00Z' }, 'alice', null);
    st.addMessage('#alpha', { id: '3', sender: 'alice', text: 'own msg', time: '2026-12-10T10:02:00Z' }, 'alice', '#alpha');

    const sorted = st.getSortedBuffers();
    expect(sorted.map((b) => b.name)).toEqual(['#ops', '#zeta', '#alpha']);
    expect(sorted[0].mention).toBe(true);
    expect(sorted[1].unread).toBe(1);
    expect(sorted[2].unread).toBe(0);
  });
});
```

Create `plugin/src/irc/client.test.ts`:
```ts
import { describe, expect, it, vi } from 'vitest';
import { SojuClient } from './client';

class FakeWS {
  static instances: FakeWS[] = [];
  sent: string[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: string }) => void) | null = null;
  onclose: (() => void) | null = null;
  readyState = 1;
  constructor(public url: string) {
    FakeWS.instances.push(this);
  }
  send(data: string) {
    this.sent.push(data);
  }
  close() {
    this.readyState = 3;
    this.onclose?.();
  }
  emit(line: string) {
    this.onmessage?.({ data: line + '\r\n' });
  }
}

describe('SojuClient', () => {
  it('completes CAP/SASL handshake and ingests PRIVMSG', () => {
    FakeWS.instances = [];
    const client = new SojuClient((url) => new FakeWS(url) as unknown as WebSocket);
    const onChange = vi.fn();
    client.onStateChange(onChange);
    client.connect({ wsUrl: 'wss://irc.example.com/ws', username: 'alice', password: 'pw', nick: 'alice' });

    const ws = FakeWS.instances[0];
    ws.onopen?.();
    expect(ws.sent.some((s) => s.includes('CAP LS 302'))).toBe(true);

    ws.emit(':soju CAP * LS :sasl chathistory server-time message-tags echo-message read-marker');
    ws.emit(':soju CAP * ACK :sasl chathistory server-time message-tags echo-message read-marker');
    ws.emit('AUTHENTICATE +');
    ws.emit(':soju 903 alice :SASL ok');
    ws.emit(':soju 001 alice :Welcome');
    expect(client.status).toBe('connected');

    ws.emit('@time=2026-12-10T10:00:00Z;msgid=m1 :bob!u@h PRIVMSG #even :hello alice');
    expect(client.store.getBuffer('#even')?.messages[0].text).toBe('hello alice');
    expect(onChange).toHaveBeenCalled();
  });
});
```

- [ ] **Step 2: Run Vitest to verify tests fail**

Run: `cd plugin && npm test`
Expected: FAIL with missing modules.

- [ ] **Step 3: Implement `parser.ts`, `store.ts`, and `client.ts`**

Create `plugin/src/irc/parser.ts`:
```ts
export interface IrcMessage {
  tags: Record<string, string>;
  prefix: string;
  command: string;
  params: string[];
}

function unescapeTag(value: string): string {
  return value.replace(/\\(.)/g, (_, ch: string) => {
    switch (ch) {
      case ':': return ';';
      case 's': return ' ';
      case '\\': return '\\';
      case 'r': return '\r';
      case 'n': return '\n';
      default: return ch;
    }
  });
}

export function parseIrcLine(raw: string): IrcMessage {
  let line = raw.replace(/\r?\n$/, '');
  const tags: Record<string, string> = {};
  let prefix = '';

  if (line.startsWith('@')) {
    const sp = line.indexOf(' ');
    if (sp === -1) return { tags, prefix, command: '', params: [] };
    for (const part of line.slice(1, sp).split(';')) {
      if (!part) continue;
      const eq = part.indexOf('=');
      if (eq === -1) tags[part] = '';
      else tags[part.slice(0, eq)] = unescapeTag(part.slice(eq + 1));
    }
    line = line.slice(sp + 1).trimStart();
  }

  if (line.startsWith(':')) {
    const sp = line.indexOf(' ');
    if (sp === -1) return { tags, prefix, command: '', params: [] };
    prefix = line.slice(1, sp);
    line = line.slice(sp + 1).trimStart();
  }

  const sp = line.indexOf(' ');
  const command = (sp === -1 ? line : line.slice(0, sp)).toUpperCase();
  const params: string[] = [];
  let rest = sp === -1 ? '' : line.slice(sp + 1).trimStart();

  while (rest.length > 0) {
    if (rest.startsWith(':')) {
      params.push(rest.slice(1));
      break;
    }
    const nextSp = rest.indexOf(' ');
    if (nextSp === -1) {
      params.push(rest);
      break;
    }
    params.push(rest.slice(0, nextSp));
    rest = rest.slice(nextSp + 1).trimStart();
  }

  return { tags, prefix, command, params };
}

export function prefixNick(prefix: string): string {
  const idx = prefix.indexOf('!');
  return idx === -1 ? prefix : prefix.slice(0, idx);
}
```

Create `plugin/src/irc/store.ts`:
```ts
export interface ChatEntry {
  id: string;
  sender: string;
  text: string;
  time: string;
}

export interface BufferState {
  name: string;
  unread: number;
  mention: boolean;
  messages: ChatEntry[];
}

const MAX_MESSAGES = 200;

export class IrcStore {
  private buffers = new Map<string, BufferState>();

  ensureBuffer(name: string): BufferState {
    let b = this.buffers.get(name);
    if (!b) {
      b = { name, unread: 0, mention: false, messages: [] };
      this.buffers.set(name, b);
    }
    return b;
  }

  addMessage(target: string, entry: ChatEntry, selfNick: string, activeTarget: string | null): void {
    const b = this.ensureBuffer(target);
    if (entry.id && b.messages.some((m) => m.id === entry.id)) return;
    b.messages.push(entry);
    if (b.messages.length > MAX_MESSAGES) {
      b.messages.splice(0, b.messages.length - MAX_MESSAGES);
    }
    const isSelf = entry.sender.toLowerCase() === selfNick.toLowerCase();
    if (!isSelf && activeTarget !== target) {
      b.unread += 1;
      const re = new RegExp(`\\b${selfNick.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\\b`, 'i');
      if (target.toLowerCase() === selfNick.toLowerCase() || re.test(entry.text)) {
        b.mention = true;
      }
    }
  }

  prependHistory(target: string, entries: ChatEntry[]): void {
    const b = this.ensureBuffer(target);
    const existing = new Set(b.messages.map((m) => m.id).filter(Boolean));
    const fresh = entries.filter((e) => !e.id || !existing.has(e.id));
    b.messages = [...fresh, ...b.messages].slice(-MAX_MESSAGES);
  }

  markRead(target: string): void {
    const b = this.buffers.get(target);
    if (b) {
      b.unread = 0;
      b.mention = false;
    }
  }

  getBuffer(name: string): BufferState | undefined {
    return this.buffers.get(name);
  }

  getSortedBuffers(): BufferState[] {
    return Array.from(this.buffers.values()).sort((a, b) => {
      if (a.mention !== b.mention) return a.mention ? -1 : 1;
      if ((a.unread > 0) !== (b.unread > 0)) return a.unread > 0 ? -1 : 1;
      return a.name.localeCompare(b.name);
    });
  }
}
```

Create `plugin/src/irc/client.ts`:
```ts
import { parseIrcLine, prefixNick } from './parser';
import { ChatEntry, IrcStore } from './store';

export interface SojuConfig {
  wsUrl: string;
  username: string;
  password: string;
  nick: string;
}

export type ConnectionStatus = 'disconnected' | 'connecting' | 'connected' | 'reconnecting';

export class SojuClient {
  readonly store = new IrcStore();
  private ws: WebSocket | null = null;
  private cfg: SojuConfig | null = null;
  private listeners = new Set<() => void>();
  private _status: ConnectionStatus = 'disconnected';
  private activeTarget: string | null = null;
  private batches = new Map<string, { target: string; entries: ChatEntry[] }>();
  private reconnectDelay = 1000;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private closedManually = false;

  constructor(private createWS: (url: string) => WebSocket = (url) => new WebSocket(url, ['text.ircv3.net'])) {}

  get status(): ConnectionStatus {
    return this._status;
  }

  setActiveTarget(target: string | null): void {
    this.activeTarget = target;
    if (target) this.store.markRead(target);
    this.emit();
  }

  onStateChange(cb: () => void): () => void {
    this.listeners.add(cb);
    return () => this.listeners.delete(cb);
  }

  private emit(): void {
    for (const cb of this.listeners) cb();
  }

  connect(cfg: SojuConfig): void {
    this.disconnect();
    this.cfg = cfg;
    this.closedManually = false;
    this.reconnectDelay = 1000;
    this.openSocket('connecting');
  }

  private openSocket(nextStatus: ConnectionStatus): void {
    if (!this.cfg) return;
    this._status = nextStatus;
    this.emit();
    const ws = this.createWS(this.cfg.wsUrl);
    this.ws = ws;

    ws.onopen = () => {
      this.sendRaw('CAP LS 302');
      this.sendRaw(`NICK ${this.cfg!.nick || this.cfg!.username}`);
      this.sendRaw(`USER ${this.cfg!.username} 0 * :${this.cfg!.username}`);
    };

    ws.onmessage = (ev) => {
      const text = typeof ev.data === 'string' ? ev.data : '';
      for (const raw of text.split('\n')) {
        if (raw.trim()) this.handleLine(raw);
      }
    };

    ws.onclose = () => {
      if (this.closedManually) {
        this._status = 'disconnected';
        this.emit();
        return;
      }
      this._status = 'reconnecting';
      this.emit();
      this.reconnectTimer = setTimeout(() => {
        this.reconnectDelay = Math.min(this.reconnectDelay * 2, 30000);
        this.openSocket('reconnecting');
      }, this.reconnectDelay);
    };
  }

  disconnect(): void {
    this.closedManually = true;
    if (this.reconnectTimer) clearTimeout(this.reconnectTimer);
    this.ws?.close();
    this.ws = null;
    this._status = 'disconnected';
    this.emit();
  }

  private sendRaw(line: string): void {
    if (this.ws && this.ws.readyState === 1) {
      this.ws.send(line + '\r\n');
    }
  }

  sendPrivmsg(target: string, text: string): void {
    this.sendRaw(`PRIVMSG ${target} :${text}`);
  }

  requestLatestHistory(target: string, limit = 25): void {
    this.sendRaw(`CHATHISTORY LATEST ${target} * ${limit}`);
  }

  requestOlderHistory(target: string, beforeTime: string, limit = 25): void {
    this.sendRaw(`CHATHISTORY BEFORE ${target} timestamp=${beforeTime} ${limit}`);
  }

  markRead(target: string): void {
    this.store.markRead(target);
    this.sendRaw(`MARKREAD ${target} timestamp=${new Date().toISOString()}`);
    this.emit();
  }

  private handleLine(raw: string): void {
    const m = parseIrcLine(raw);
    const selfNick = this.cfg?.nick || this.cfg?.username || '';
    switch (m.command) {
      case 'PING':
        if (m.params[0]) this.sendRaw(`PONG :${m.params[0]}`);
        break;
      case 'CAP':
        if (m.params[1] === 'LS') {
          this.sendRaw('CAP REQ :sasl chathistory server-time message-tags echo-message read-marker soju.im/bouncer-networks');
        } else if (m.params[1] === 'ACK') {
          this.sendRaw('AUTHENTICATE PLAIN');
        }
        break;
      case 'AUTHENTICATE':
        if (m.params[0] === '+' && this.cfg) {
          const payload = btoa(`\0${this.cfg.username}\0${this.cfg.password}`);
          this.sendRaw(`AUTHENTICATE ${payload}`);
        }
        break;
      case '903':
        this.sendRaw('CAP END');
        break;
      case '001':
        this._status = 'connected';
        this.reconnectDelay = 1000;
        if (this.activeTarget) this.requestLatestHistory(this.activeTarget);
        this.emit();
        break;
      case 'JOIN':
        if (m.params[0]) {
          this.store.ensureBuffer(m.params[0]);
          this.emit();
        }
        break;
      case 'BATCH': {
        const ref = m.params[0] || '';
        if (ref.startsWith('+') && m.params[1] === 'chathistory') {
          this.batches.set(ref.slice(1), { target: m.params[2] || '', entries: [] });
        } else if (ref.startsWith('-')) {
          const b = this.batches.get(ref.slice(1));
          if (b) {
            this.store.prependHistory(b.target, b.entries);
            this.batches.delete(ref.slice(1));
            this.emit();
          }
        }
        break;
      }
      case 'PRIVMSG': {
        if (m.params.length < 2) break;
        const sender = prefixNick(m.prefix);
        const rawTarget = m.params[0];
        const target = rawTarget.toLowerCase() === selfNick.toLowerCase() ? sender : rawTarget;
        const entry: ChatEntry = {
          id: m.tags.msgid || `${m.tags.time || Date.now()}-${sender}-${m.params[1].slice(0, 16)}`,
          sender,
          text: m.params[1],
          time: m.tags.time || new Date().toISOString(),
        };
        const batchId = m.tags.batch;
        if (batchId && this.batches.has(batchId)) {
          this.batches.get(batchId)!.entries.push(entry);
        } else {
          this.store.addMessage(target, entry, selfNick, this.activeTarget);
          this.emit();
        }
        break;
      }
    }
  }
}
```

- [ ] **Step 4: Run Vitest to verify tests pass**

Run: `cd plugin && npm test`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add plugin/src/irc/
git commit -m "feat(plugin): add IRCv3 WebSocket client and buffer store"
```

---

## Task 8: Audio Capture Buffer & Hold-to-Speak Voice State Machine

**Files:**
- Create: `plugin/src/audio/wav.ts`
- Test: `plugin/src/audio/wav.test.ts`
- Create: `plugin/src/audio/voice.ts`
- Test: `plugin/src/audio/voice.test.ts`

**Interfaces:**
- Consumes: none
- Produces:
  - `export const MIN_RECORDING_BYTES = 9600` (300ms @ 16kHz 16-bit mono)
  - `export const MAX_RECORDING_BYTES = 1920000` (60s @ 16kHz 16-bit mono)
  - `export function concatPcmChunks(chunks: Uint8Array[], maxBytes?: number): Uint8Array`
  - `export type VoiceState = { kind: 'idle' } | { kind: 'recording' } | { kind: 'transcribing' } | { kind: 'confirming'; transcript: string; target: string } | { kind: 'notice'; message: string }`
  - `export class VoiceController { startRecording(target: string): Promise<void>; pushPcm(chunk: Uint8Array): void; stopAndTranscribe(): Promise<void>; confirmSend(): void; cancelConfirm(): void; get state(): VoiceState }`

- [ ] **Step 1: Write failing tests for PCM buffer and VoiceController**

Create `plugin/src/audio/wav.test.ts`:
```ts
import { describe, expect, it } from 'vitest';
import { concatPcmChunks, MAX_RECORDING_BYTES } from './wav';

describe('concatPcmChunks', () => {
  it('concatenates chunks and enforces max byte cap', () => {
    const a = new Uint8Array([1, 2, 3]);
    const b = new Uint8Array([4, 5, 6]);
    expect(Array.from(concatPcmChunks([a, b], 5))).toEqual([1, 2, 3, 4, 5]);
    expect(MAX_RECORDING_BYTES).toBe(1920000);
  });
});
```

Create `plugin/src/audio/voice.test.ts`:
```ts
import { describe, expect, it, vi } from 'vitest';
import { MIN_RECORDING_BYTES } from './wav';
import { VoiceController } from './voice';

describe('VoiceController', () => {
  it('supports confirm mode (default) and guarantees audioControl(false)', async () => {
    const audioControl = vi.fn().mockResolvedValue(true);
    const transcribe = vi.fn().mockResolvedValue('hello channel');
    const onSend = vi.fn();
    const onState = vi.fn();

    const vc = new VoiceController({
      audioControl,
      transcribe,
      onSend,
      onState,
      getMode: () => 'confirm',
    });

    await vc.startRecording('#even');
    expect(vc.state.kind).toBe('recording');
    vc.pushPcm(new Uint8Array(MIN_RECORDING_BYTES));
    await vc.stopAndTranscribe();

    expect(audioControl).toHaveBeenLastCalledWith(false);
    expect(vc.state).toEqual({ kind: 'confirming', transcript: 'hello channel', target: '#even' });

    vc.confirmSend();
    expect(onSend).toHaveBeenCalledWith('#even', 'hello channel');
    expect(vc.state.kind).toBe('idle');
  });

  it('sends immediately in instant mode and ignores <300ms taps', async () => {
    const audioControl = vi.fn().mockResolvedValue(true);
    const transcribe = vi.fn().mockResolvedValue('fast reply');
    const onSend = vi.fn();

    const vc = new VoiceController({
      audioControl,
      transcribe,
      onSend,
      onState: () => {},
      getMode: () => 'instant',
    });

    await vc.startRecording('#even');
    vc.pushPcm(new Uint8Array(100)); // too short
    await vc.stopAndTranscribe();
    expect(transcribe).not.toHaveBeenCalled();
    expect(vc.state.kind).toBe('notice');

    await vc.startRecording('#even');
    vc.pushPcm(new Uint8Array(MIN_RECORDING_BYTES));
    await vc.stopAndTranscribe();
    expect(onSend).toHaveBeenCalledWith('#even', 'fast reply');
  });
});
```

- [ ] **Step 2: Run Vitest to verify tests fail**

Run: `cd plugin && npm test`
Expected: FAIL.

- [ ] **Step 3: Implement `plugin/src/audio/wav.ts` and `plugin/src/audio/voice.ts`**

Create `plugin/src/audio/wav.ts`:
```ts
export const MIN_RECORDING_BYTES = 9600; // 300ms @ 16kHz 16-bit mono
export const MAX_RECORDING_BYTES = 1920000; // 60s @ 16kHz 16-bit mono

export function concatPcmChunks(chunks: Uint8Array[], maxBytes = MAX_RECORDING_BYTES): Uint8Array {
  let total = 0;
  for (const c of chunks) {
    total = Math.min(maxBytes, total + c.byteLength);
  }
  const out = new Uint8Array(total);
  let offset = 0;
  for (const c of chunks) {
    if (offset >= total) break;
    const take = Math.min(c.byteLength, total - offset);
    out.set(c.subarray(0, take), offset);
    offset += take;
  }
  return out;
}

export async function uploadPcmToSTT(companionUrl: string, pairToken: string, pcm: Uint8Array): Promise<string> {
  const base = companionUrl.replace(/\/+$/, '');
  const resp = await fetch(`${base}/api/stt`, {
    method: 'POST',
    headers: {
      'Authorization': `Bearer ${pairToken}`,
      'Content-Type': 'audio/pcm',
    },
    body: new Blob([pcm.slice()]),
  });
  if (!resp.ok) {
    throw new Error(`STT failed (${resp.status})`);
  }
  const data = (await resp.json()) as { text?: string };
  return (data.text || '').trim();
}
```

Create `plugin/src/audio/voice.ts`:
```ts
import { concatPcmChunks, MAX_RECORDING_BYTES, MIN_RECORDING_BYTES } from './wav';

export type VoiceSendMode = 'confirm' | 'instant';

export type VoiceState =
  | { kind: 'idle' }
  | { kind: 'recording' }
  | { kind: 'transcribing' }
  | { kind: 'confirming'; transcript: string; target: string }
  | { kind: 'notice'; message: string };

export interface VoiceDeps {
  audioControl: (isOpen: boolean) => Promise<boolean>;
  transcribe: (pcm: Uint8Array) => Promise<string>;
  onSend: (target: string, text: string) => void;
  onState: (state: VoiceState) => void;
  getMode: () => VoiceSendMode;
}

export class VoiceController {
  private _state: VoiceState = { kind: 'idle' };
  private chunks: Uint8Array[] = [];
  private totalBytes = 0;
  private target = '';

  constructor(private deps: VoiceDeps) {}

  get state(): VoiceState {
    return this._state;
  }

  private setState(next: VoiceState): void {
    this._state = next;
    this.deps.onState(next);
  }

  async startRecording(target: string): Promise<void> {
    this.target = target;
    this.chunks = [];
    this.totalBytes = 0;
    this.setState({ kind: 'recording' });
    await this.deps.audioControl(true);
  }

  pushPcm(chunk: Uint8Array): void {
    if (this._state.kind !== 'recording') return;
    if (this.totalBytes >= MAX_RECORDING_BYTES) return;
    this.chunks.push(chunk);
    this.totalBytes += chunk.byteLength;
  }

  async stopAndTranscribe(): Promise<void> {
    if (this._state.kind !== 'recording') return;
    const pcm = concatPcmChunks(this.chunks);
    this.chunks = [];
    this.totalBytes = 0;
    try {
      await this.deps.audioControl(false);
    } catch {
      // ensure we continue even if host reports already closed
    }

    if (pcm.byteLength < MIN_RECORDING_BYTES) {
      this.setState({ kind: 'notice', message: 'Hold longer to speak' });
      return;
    }

    this.setState({ kind: 'transcribing' });
    try {
      const text = (await this.deps.transcribe(pcm)).trim();
      if (!text) {
        this.setState({ kind: 'notice', message: 'No speech detected' });
        return;
      }
      if (this.deps.getMode() === 'instant') {
        this.deps.onSend(this.target, text);
        this.setState({ kind: 'notice', message: 'Sent' });
      } else {
        this.setState({ kind: 'confirming', transcript: text, target: this.target });
      }
    } catch {
      this.setState({ kind: 'notice', message: 'STT error' });
    }
  }

  confirmSend(): void {
    if (this._state.kind !== 'confirming') return;
    const { target, transcript } = this._state;
    this.deps.onSend(target, transcript);
    this.setState({ kind: 'idle' });
  }

  cancelConfirm(): void {
    this.setState({ kind: 'idle' });
  }
}
```

- [ ] **Step 4: Run Vitest**

Run: `cd plugin && npm test`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add plugin/src/audio/
git commit -m "feat(plugin): add PCM audio buffer and hold-to-speak voice state machine"
```

---

## Task 9: Glasses UI Controller & Text Formatting (`576×288`)

**Files:**
- Create: `plugin/src/ui/format.ts`
- Test: `plugin/src/ui/format.test.ts`
- Create: `plugin/src/ui/controller.ts`
- Test: `plugin/src/ui/controller.test.ts`

**Interfaces:**
- Consumes: `SojuClient`, `VoiceController`, `@evenrealities/even_hub_sdk` (`CreateStartUpPageContainer`, `RebuildPageContainer`, `TextContainerProperty`, `ListContainerProperty`, `ListItemContainerProperty`, `MenuContainerProperty`, `MenuItemProperty`, `OsEventTypeList`, `EvenHubEvent`)
- Produces:
  - `export function formatBufferLabel(b: BufferState): string`
  - `export function formatChatTranscript(messages: ChatEntry[], maxChars?: number): string`
  - `export class GlassesUIController { init(): Promise<void>; render(): Promise<void>; handleEvent(event: EvenHubEvent): Promise<void>; get view(): 'list' | 'chat' | 'confirm' }`

- [ ] **Step 1: Write failing tests for formatting and GlassesUIController**

Create `plugin/src/ui/format.test.ts`:
```ts
import { describe, expect, it } from 'vitest';
import { formatBufferLabel, formatChatTranscript } from './format';

describe('Glasses formatting', () => {
  it('formats unread and mention badges', () => {
    expect(formatBufferLabel({ name: '#even', unread: 2, mention: true, messages: [] })).toBe('[2*] #even');
    expect(formatBufferLabel({ name: '#ops', unread: 1, mention: false, messages: [] })).toBe('[1] #ops');
    expect(formatBufferLabel({ name: '#general', unread: 0, mention: false, messages: [] })).toBe('#general');
  });

  it('formats chat transcript newest last', () => {
    const out = formatChatTranscript([
      { id: '1', sender: 'alice', text: 'hi', time: '' },
      { id: '2', sender: 'bob', text: 'yo', time: '' },
    ]);
    expect(out).toBe('<alice> hi\n<bob> yo');
  });
});
```

Create `plugin/src/ui/controller.test.ts`:
```ts
import { describe, expect, it, vi } from 'vitest';
import { OsEventTypeList } from '@evenrealities/even_hub_sdk';
import { SojuClient } from '../irc/client';
import { VoiceController } from '../audio/voice';
import { GlassesUIController } from './controller';

describe('GlassesUIController', () => {
  it('navigates from channel list to chat and back on double click', async () => {
    const bridge = {
      createStartUpPageContainer: vi.fn().mockResolvedValue(0),
      rebuildPageContainer: vi.fn().mockResolvedValue(true),
      textContainerUpgrade: vi.fn().mockResolvedValue(true),
      setLocalStorage: vi.fn().mockResolvedValue(true),
      getLocalStorage: vi.fn().mockResolvedValue(''),
    };
    const irc = new SojuClient();
    irc.store.ensureBuffer('#even');
    const voice = new VoiceController({
      audioControl: vi.fn().mockResolvedValue(true),
      transcribe: vi.fn().mockResolvedValue('hi'),
      onSend: vi.fn(),
      onState: vi.fn(),
      getMode: () => 'confirm',
    });

    const ui = new GlassesUIController(bridge as never, irc, voice, vi.fn());
    await ui.init();
    expect(ui.view).toBe('list');
    expect(bridge.createStartUpPageContainer).toHaveBeenCalledTimes(1);

    await ui.handleEvent({ listEvent: { currentSelectItemIndex: 0, eventType: OsEventTypeList.CLICK_EVENT } } as never);
    expect(ui.view).toBe('chat');

    await ui.handleEvent({ sysEvent: { eventType: OsEventTypeList.DOUBLE_CLICK_EVENT } } as never);
    expect(ui.view).toBe('list');
  });
});
```

- [ ] **Step 2: Run Vitest to verify tests fail**

Run: `cd plugin && npm test`
Expected: FAIL.

- [ ] **Step 3: Implement `plugin/src/ui/format.ts` and `plugin/src/ui/controller.ts`**

Create `plugin/src/ui/format.ts`:
```ts
import type { BufferState, ChatEntry } from '../irc/store';

export function formatBufferLabel(b: BufferState): string {
  if (b.unread > 0 && b.mention) return `[${b.unread}*] ${b.name}`;
  if (b.unread > 0) return `[${b.unread}] ${b.name}`;
  return b.name;
}

export function formatChatTranscript(messages: ChatEntry[], maxChars = 1800): string {
  if (messages.length === 0) return '(no messages yet)';
  const lines = messages.map((m) => `<${m.sender}> ${m.text}`);
  let joined = lines.join('\n');
  if (joined.length > maxChars) {
    joined = joined.slice(joined.length - maxChars);
    const nl = joined.indexOf('\n');
    if (nl !== -1) joined = joined.slice(nl + 1);
  }
  return joined;
}
```

Create `plugin/src/ui/controller.ts`:
```ts
import {
  CreateStartUpPageContainer,
  ListContainerProperty,
  ListItemContainerProperty,
  MenuContainerProperty,
  MenuItemProperty,
  OsEventTypeList,
  RebuildPageContainer,
  TextContainerProperty,
  type EvenAppBridge,
  type EvenHubEvent,
} from '@evenrealities/even_hub_sdk';
import type { SojuClient } from '../irc/client';
import type { VoiceController } from '../audio/voice';
import { formatBufferLabel, formatChatTranscript } from './format';

const MENU_REFRESH = 1;
const MENU_MARK_READ = 2;
const MENU_TOGGLE_MIC = 3;
const BG_STATE_KEY = 'soju_evenhub_bg_state';

export class GlassesUIController {
  private _view: 'list' | 'chat' | 'confirm' = 'list';
  private activeBuffer: string | null = null;
  private initialized = false;

  constructor(
    private bridge: Pick<
      EvenAppBridge,
      'createStartUpPageContainer' | 'rebuildPageContainer' | 'textContainerUpgrade' | 'setLocalStorage' | 'getLocalStorage'
    >,
    private irc: SojuClient,
    private voice: VoiceController,
    private onToggleMic: () => void,
  ) {}

  get view(): 'list' | 'chat' | 'confirm' {
    return this._view;
  }

  private buildMenu(): MenuContainerProperty {
    return new MenuContainerProperty({
      menuItems: [
        new MenuItemProperty({ itemID: MENU_REFRESH, itemName: 'Refresh Channels' }),
        new MenuItemProperty({ itemID: MENU_MARK_READ, itemName: 'Mark Read' }),
        new MenuItemProperty({ itemID: MENU_TOGGLE_MIC, itemName: 'Toggle Mic' }),
      ],
    });
  }

  async init(): Promise<void> {
    try {
      const saved = await this.bridge.getLocalStorage(BG_STATE_KEY);
      if (saved) {
        const parsed = JSON.parse(saved) as { view?: 'list' | 'chat'; activeBuffer?: string | null };
        if (parsed.view === 'chat' && parsed.activeBuffer) {
          this._view = 'chat';
          this.activeBuffer = parsed.activeBuffer;
          this.irc.setActiveTarget(parsed.activeBuffer);
        }
      }
    } catch {
      // ignore corrupted state
    }
    await this.render();
  }

  private async persistState(): Promise<void> {
    try {
      await this.bridge.setLocalStorage(
        BG_STATE_KEY,
        JSON.stringify({ view: this._view === 'confirm' ? 'chat' : this._view, activeBuffer: this.activeBuffer }),
      );
    } catch {
      // ignore
    }
  }

  async render(): Promise<void> {
    const vState = this.voice.state;
    if (vState.kind === 'confirming') {
      this._view = 'confirm';
    } else if (this._view === 'confirm') {
      this._view = 'chat';
    }

    const menuObject = this.buildMenu();
    let payload: CreateStartUpPageContainer | RebuildPageContainer;

    if (this._view === 'list') {
      const buffers = this.irc.store.getSortedBuffers();
      const labels = buffers.length > 0 ? buffers.map(formatBufferLabel) : ['(No channels — check phone settings)'];
      const header = new TextContainerProperty({
        containerID: 1,
        containerName: 'header',
        xPosition: 16,
        yPosition: 8,
        width: 544,
        height: 36,
        content: `IRC · ${this.irc.status}`,
      });
      const list = new ListContainerProperty({
        containerID: 2,
        containerName: 'channels',
        xPosition: 16,
        yPosition: 52,
        width: 544,
        height: 228,
        isEventCapture: 1,
        itemContainer: new ListItemContainerProperty({
          itemCount: labels.length,
          itemName: labels,
        }),
      });
      const data = { containerTotalNum: 2, textObject: [header], listObject: [list], menuObject };
      payload = this.initialized ? new RebuildPageContainer(data) : new CreateStartUpPageContainer(data);
    } else if (this._view === 'confirm' && vState.kind === 'confirming') {
      const header = new TextContainerProperty({
        containerID: 1,
        containerName: 'header',
        xPosition: 16,
        yPosition: 8,
        width: 544,
        height: 36,
        content: `Send to ${vState.target}? (Tap=Send, 2x=Cancel)`,
      });
      const body = new TextContainerProperty({
        containerID: 2,
        containerName: 'confirm',
        xPosition: 16,
        yPosition: 52,
        width: 544,
        height: 228,
        isEventCapture: 1,
        content: vState.transcript,
      });
      const data = { containerTotalNum: 2, textObject: [header, body], menuObject };
      payload = this.initialized ? new RebuildPageContainer(data) : new CreateStartUpPageContainer(data);
    } else {
      const target = this.activeBuffer || '(none)';
      const buf = this.activeBuffer ? this.irc.store.getBuffer(this.activeBuffer) : undefined;
      let statusTag: string = this.irc.status;
      if (vState.kind === 'recording') statusTag = 'REC • Listening...';
      else if (vState.kind === 'transcribing') statusTag = 'Transcribing...';
      else if (vState.kind === 'notice') statusTag = vState.message;

      const header = new TextContainerProperty({
        containerID: 1,
        containerName: 'header',
        xPosition: 16,
        yPosition: 8,
        width: 544,
        height: 36,
        content: `${target} · ${statusTag}`,
      });
      const chat = new TextContainerProperty({
        containerID: 2,
        containerName: 'chat',
        xPosition: 16,
        yPosition: 52,
        width: 544,
        height: 228,
        isEventCapture: 1,
        content: formatChatTranscript(buf?.messages || []),
      });
      const data = { containerTotalNum: 2, textObject: [header, chat], menuObject };
      payload = this.initialized ? new RebuildPageContainer(data) : new CreateStartUpPageContainer(data);
    }

    if (!this.initialized) {
      await this.bridge.createStartUpPageContainer(payload as CreateStartUpPageContainer);
      this.initialized = true;
    } else {
      await this.bridge.rebuildPageContainer(payload as RebuildPageContainer);
    }
  }

  async handleEvent(event: EvenHubEvent): Promise<void> {
    if (event.audioEvent?.audioPcm) {
      this.voice.pushPcm(event.audioEvent.audioPcm);
      return;
    }

    if (event.menuItemClickEvent) {
      switch (event.menuItemClickEvent.itemID) {
        case MENU_REFRESH:
          if (this.activeBuffer) this.irc.requestLatestHistory(this.activeBuffer);
          await this.render();
          return;
        case MENU_MARK_READ:
          if (this.activeBuffer) this.irc.markRead(this.activeBuffer);
          await this.render();
          return;
        case MENU_TOGGLE_MIC:
          this.onToggleMic();
          return;
      }
    }

    if (event.listEvent && this._view === 'list') {
      const type = event.listEvent.eventType ?? OsEventTypeList.CLICK_EVENT;
      if (type === OsEventTypeList.CLICK_EVENT) {
        const idx = event.listEvent.currentSelectItemIndex ?? 0;
        const buffers = this.irc.store.getSortedBuffers();
        if (buffers[idx]) {
          this.activeBuffer = buffers[idx].name;
          this._view = 'chat';
          this.irc.setActiveTarget(this.activeBuffer);
          this.irc.requestLatestHistory(this.activeBuffer);
          await this.persistState();
          await this.render();
        }
      }
      return;
    }

    if (event.textEvent && this._view === 'chat') {
      if (event.textEvent.eventType === OsEventTypeList.SCROLL_TOP_EVENT && this.activeBuffer) {
        const buf = this.irc.store.getBuffer(this.activeBuffer);
        const oldest = buf?.messages[0]?.time;
        if (oldest) this.irc.requestOlderHistory(this.activeBuffer, oldest);
      }
      return;
    }

    const sys = event.sysEvent;
    if (!sys) return;
    const type = sys.eventType ?? OsEventTypeList.CLICK_EVENT;

    if (type === OsEventTypeList.FOREGROUND_EXIT_EVENT) {
      await this.persistState();
      return;
    }
    if (type === OsEventTypeList.FOREGROUND_ENTER_EVENT) {
      if (this.activeBuffer) this.irc.requestLatestHistory(this.activeBuffer);
      await this.render();
      return;
    }

    if (this._view === 'confirm') {
      if (type === OsEventTypeList.CLICK_EVENT) {
        this.voice.confirmSend();
        this._view = 'chat';
        await this.render();
      } else if (type === OsEventTypeList.DOUBLE_CLICK_EVENT) {
        this.voice.cancelConfirm();
        this._view = 'chat';
        await this.render();
      }
      return;
    }

    if (this._view === 'chat') {
      if (type === OsEventTypeList.DOUBLE_CLICK_EVENT) {
        this._view = 'list';
        this.irc.setActiveTarget(null);
        await this.persistState();
        await this.render();
      } else if (type === OsEventTypeList.LONG_PRESS_EVENT && this.activeBuffer) {
        await this.voice.startRecording(this.activeBuffer);
      } else if (type === OsEventTypeList.LONG_PRESS_RELEASE_EVENT) {
        await this.voice.stopAndTranscribe();
      }
    }
  }
}
```

- [ ] **Step 4: Run Vitest**

Run: `cd plugin && npm test`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add plugin/src/ui/
git commit -m "feat(plugin): add Glasses UI controller and 576x288 text formatter"
```

---

## Task 10: Phone Settings, Main Entrypoint & Full Verification

**Files:**
- Create: `plugin/src/settings/settings.ts`
- Test: `plugin/src/settings/settings.test.ts`
- Create: `plugin/src/main.ts`

**Interfaces:**
- Consumes: `SojuClient`, `VoiceController`, `GlassesUIController`, `uploadPcmToSTT`, `waitForEvenAppBridge`, `AudioInputSource`
- Produces: Complete runnable Even Hub Plugin + `.ehpk` package

- [ ] **Step 1: Write failing settings test**

Create `plugin/src/settings/settings.test.ts`:
```ts
import { describe, expect, it, vi } from 'vitest';
import { DEFAULT_SETTINGS, loadSettings, saveSettings } from './settings';

describe('settings persistence', () => {
  it('saves and loads settings through bridge localStorage', async () => {
    const map = new Map<string, string>();
    const bridge = {
      setLocalStorage: vi.fn(async (k: string, v: string) => { map.set(k, v); return true; }),
      getLocalStorage: vi.fn(async (k: string) => map.get(k) ?? ''),
    };
    const next = { ...DEFAULT_SETTINGS, username: 'alice', voiceSendMode: 'instant' as const };
    await saveSettings(bridge, next);
    const loaded = await loadSettings(bridge);
    expect(loaded.username).toBe('alice');
    expect(loaded.voiceSendMode).toBe('instant');
  });
});
```

- [ ] **Step 2: Run Vitest to verify it fails**

Run: `cd plugin && npm test`
Expected: FAIL.

- [ ] **Step 3: Implement `plugin/src/settings/settings.ts` and `plugin/src/main.ts`**

Create `plugin/src/settings/settings.ts`:
```ts
import type { VoiceSendMode } from '../audio/voice';

export interface AppSettings {
  sojuWsUrl: string;
  username: string;
  password: string;
  nick: string;
  companionUrl: string;
  pinnedChannels: string[];
  micSource: 'glasses' | 'phone';
  voiceSendMode: VoiceSendMode;
  pairToken: string;
}

export const DEFAULT_SETTINGS: AppSettings = {
  sojuWsUrl: '',
  username: '',
  password: '',
  nick: '',
  companionUrl: '',
  pinnedChannels: [],
  micSource: 'glasses',
  voiceSendMode: 'confirm',
  pairToken: '',
};

const SETTINGS_KEY = 'soju_evenhub_settings_v1';

export interface StorageBridge {
  setLocalStorage(key: string, value: string): Promise<boolean>;
  getLocalStorage(key: string): Promise<string>;
}

export async function loadSettings(bridge: StorageBridge): Promise<AppSettings> {
  try {
    const raw = await bridge.getLocalStorage(SETTINGS_KEY);
    if (!raw) return { ...DEFAULT_SETTINGS };
    return { ...DEFAULT_SETTINGS, ...(JSON.parse(raw) as Partial<AppSettings>) };
  } catch {
    return { ...DEFAULT_SETTINGS };
  }
}

export async function saveSettings(bridge: StorageBridge, settings: AppSettings): Promise<void> {
  await bridge.setLocalStorage(SETTINGS_KEY, JSON.stringify(settings));
}

export async function pairWithCompanion(settings: AppSettings): Promise<string> {
  const base = settings.companionUrl.replace(/\/+$/, '');
  const resp = await fetch(`${base}/api/pair`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      pairToken: settings.pairToken,
      sojuWsUrl: settings.sojuWsUrl,
      username: settings.username,
      password: settings.password,
      nick: settings.nick || settings.username,
      pinnedChannels: settings.pinnedChannels,
    }),
  });
  if (!resp.ok) {
    throw new Error(`Companion pair failed (${resp.status})`);
  }
  const data = (await resp.json()) as { pairToken: string };
  return data.pairToken;
}
```

Create `plugin/src/main.ts`:
```ts
import { AudioInputSource, waitForEvenAppBridge } from '@evenrealities/even_hub_sdk';
import { uploadPcmToSTT } from './audio/wav';
import { VoiceController } from './audio/voice';
import { SojuClient } from './irc/client';
import { AppSettings, loadSettings, pairWithCompanion, saveSettings } from './settings/settings';
import { GlassesUIController } from './ui/controller';

function bindSettingsForm(initial: AppSettings, onSave: (next: AppSettings) => Promise<void>): (msg: string) => void {
  const getInput = (id: string) => document.getElementById(id) as HTMLInputElement | HTMLSelectElement | null;
  const setStatus = (msg: string) => {
    const el = document.getElementById('status');
    if (el) el.textContent = msg;
  };

  if (getInput('sojuWsUrl')) getInput('sojuWsUrl')!.value = initial.sojuWsUrl;
  if (getInput('username')) getInput('username')!.value = initial.username;
  if (getInput('password')) getInput('password')!.value = initial.password;
  if (getInput('nick')) getInput('nick')!.value = initial.nick;
  if (getInput('companionUrl')) getInput('companionUrl')!.value = initial.companionUrl;
  if (getInput('pinnedChannels')) getInput('pinnedChannels')!.value = initial.pinnedChannels.join(', ');
  if (getInput('micSource')) getInput('micSource')!.value = initial.micSource;
  if (getInput('voiceSendMode')) getInput('voiceSendMode')!.value = initial.voiceSendMode;

  const form = document.getElementById('settings-form');
  form?.addEventListener('submit', async (e) => {
    e.preventDefault();
    const pinned = (getInput('pinnedChannels')?.value || '')
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean);
    const next: AppSettings = {
      ...initial,
      sojuWsUrl: getInput('sojuWsUrl')?.value.trim() || '',
      username: getInput('username')?.value.trim() || '',
      password: getInput('password')?.value || '',
      nick: getInput('nick')?.value.trim() || '',
      companionUrl: getInput('companionUrl')?.value.trim() || '',
      pinnedChannels: pinned,
      micSource: (getInput('micSource')?.value as 'glasses' | 'phone') || 'glasses',
      voiceSendMode: (getInput('voiceSendMode')?.value as 'confirm' | 'instant') || 'confirm',
    };
    setStatus('Pairing & connecting...');
    try {
      await onSave(next);
      setStatus('Connected & paired');
    } catch (err) {
      setStatus(`Error: ${err instanceof Error ? err.message : String(err)}`);
    }
  });
  return setStatus;
}

async function bootstrap(): Promise<void> {
  const bridge = await waitForEvenAppBridge();
  let settings = await loadSettings(bridge);
  const irc = new SojuClient();

  let ui: GlassesUIController | null = null;
  const voice = new VoiceController({
    audioControl: (isOpen) =>
      bridge.audioControl(
        isOpen,
        settings.micSource === 'phone' ? AudioInputSource.Phone : AudioInputSource.Glasses,
      ),
    transcribe: (pcm) => uploadPcmToSTT(settings.companionUrl, settings.pairToken, pcm),
    onSend: (target, text) => irc.sendPrivmsg(target, text),
    onState: () => {
      void ui?.render();
    },
    getMode: () => settings.voiceSendMode,
  });

  ui = new GlassesUIController(bridge, irc, voice, () => {
    settings = { ...settings, micSource: settings.micSource === 'glasses' ? 'phone' : 'glasses' };
    void saveSettings(bridge, settings);
  });

  irc.onStateChange(() => {
    void ui?.render();
  });

  bridge.onEvenHubEvent((event) => {
    void ui?.handleEvent(event);
  });

  await ui.init();

  const applyAndConnect = async (next: AppSettings) => {
    if (next.companionUrl) {
      next.pairToken = await pairWithCompanion(next);
    }
    settings = next;
    await saveSettings(bridge, settings);
    for (const ch of settings.pinnedChannels) {
      irc.store.ensureBuffer(ch);
    }
    if (settings.sojuWsUrl && settings.username) {
      irc.connect({
        wsUrl: settings.sojuWsUrl,
        username: settings.username,
        password: settings.password,
        nick: settings.nick || settings.username,
      });
    }
  };

  const setStatus = bindSettingsForm(settings, applyAndConnect);
  if (settings.sojuWsUrl && settings.username) {
    for (const ch of settings.pinnedChannels) irc.store.ensureBuffer(ch);
    irc.connect({
      wsUrl: settings.sojuWsUrl,
      username: settings.username,
      password: settings.password,
      nick: settings.nick || settings.username,
    });
    setStatus('Connecting...');
  }
}

void bootstrap();
```

- [ ] **Step 4: Run full test suite, build, and `evenhub pack` check**

Run:
```bash
cd companion && go test -v ./...
cd ../plugin && npm test && npm run build
evenhub pack plugin/app.json plugin/dist --out /tmp/soju-irc-test.ehpk
```
Expected: All Go tests PASS, all Vitest tests PASS, `tsc --noEmit && vite build` succeeds with `plugin/dist/widget/manifest.json` + `layout.json` + `fixture.json` + `icon.png`, and `evenhub pack` succeeds.

- [ ] **Step 5: Commit**

```bash
git add plugin/src/settings/ plugin/src/main.ts
git commit -m "feat(plugin): add phone settings UI and EvenAppBridge entrypoint"
```
