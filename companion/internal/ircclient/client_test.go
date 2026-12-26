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
	if len(snap.Buffers) != 1 || snap.Buffers[0].Name != "#even" || snap.Buffers[0].Unread != 1 || !snap.Buffers[0].Mention || snap.Buffers[0].LastMessage != "<bob> hi alice" {
		t.Fatalf("unexpected buffers: %+v", snap.Buffers)
	}
}

func TestWSClientCancelPendingRead(t *testing.T) {
	for _, stage := range []string{"login", "history"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			release := make(chan struct{})
			upgrader := websocket.Upgrader{}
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
					line := string(data)
					if strings.HasPrefix(line, "USER ") && stage == "history" {
						_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju 001 alice :Welcome"))
						continue
					}
					if strings.HasPrefix(line, "USER ") || strings.HasPrefix(line, "CHATHISTORY ") {
						cancel()
						<-release // Keep the peer open without sending a reply.
						return
					}
				}
			}))
			defer srv.Close()
			defer close(release)

			url := "ws" + strings.TrimPrefix(srv.URL, "http")
			done := make(chan error, 1)
			go func() {
				client := WSClient{}
				if stage == "login" {
					done <- client.VerifyLogin(ctx, url, "alice", "test", "alice")
					return
				}
				_, err := client.FetchSnapshot(ctx, url, "alice", "test", "alice", []string{"#even"}, time.Time{})
				done <- err
			}()
			<-ctx.Done()
			if ctx.Err() != context.Canceled {
				t.Fatal("peer did not reach the cancellation point")
			}
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("cancelled call succeeded")
				}
			case <-time.After(time.Second):
				t.Fatal("client still waiting for a reply after cancellation")
			}
		})
	}
}

func TestParseLineEdgeCases(t *testing.T) {
	line := "@draft/reply=id\\:1\\s2\\\\3\\r\\n;flag :irc.example.com NOTICE * :server notice\r\n"
	msg := ParseLine(line)
	if msg.Tags["draft/reply"] != "id;1 2\\3\r\n" {
		t.Fatalf("unexpected unescaped tag: %q", msg.Tags["draft/reply"])
	}
	if val, ok := msg.Tags["flag"]; !ok || val != "" {
		t.Fatalf("expected empty flag tag, got %q (%v)", val, ok)
	}
	if msg.Prefix != "irc.example.com" || msg.Command != "NOTICE" {
		t.Fatalf("unexpected prefix/cmd: %+v", msg)
	}
	if len(msg.Params) != 2 || msg.Params[0] != "*" || msg.Params[1] != "server notice" {
		t.Fatalf("unexpected params: %+v", msg.Params)
	}
	if got := PrefixNick("bob!user@host"); got != "bob" {
		t.Fatalf("PrefixNick: got %q, want bob", got)
	}
	if got := PrefixNick("irc.example.com"); got != "irc.example.com" {
		t.Fatalf("PrefixNick: got %q, want irc.example.com", got)
	}
}

func TestWSClientVerifyLoginAndAuthFailure(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	failAuth := false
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
					_ = conn.WriteMessage(websocket.TextMessage, []byte("PING :12345"))
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju CAP * LS * :multi-prefix"))
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju CAP * LS :sasl chathistory server-time message-tags"))
				case strings.HasPrefix(raw, "CAP REQ"):
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju CAP * ACK :sasl chathistory server-time message-tags"))
				case strings.HasPrefix(raw, "AUTHENTICATE PLAIN"):
					_ = conn.WriteMessage(websocket.TextMessage, []byte("AUTHENTICATE +"))
				case strings.HasPrefix(raw, "AUTHENTICATE "):
					if failAuth {
						_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju 904 alice :SASL authentication failed"))
					} else {
						_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju 903 alice :SASL authentication successful"))
					}
				case strings.HasPrefix(raw, "CAP END"):
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju 001 alice :Welcome to soju"))
				}
			}
		}
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	c := &WSClient{}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if err := c.VerifyLogin(ctx, wsURL, "alice", "secret", ""); err != nil {
		t.Fatalf("VerifyLogin: %v", err)
	}

	failAuth = true
	if err := c.VerifyLogin(ctx, wsURL, "alice", "wrong", "alice"); err == nil {
		t.Fatalf("expected SASL failure error")
	}
}

func TestWSClientFetchSnapshotSinceAndFail(t *testing.T) {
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
				case strings.HasPrefix(raw, "CHATHISTORY AFTER #ops timestamp=2026-12-10T09:00:00.000Z 20"):
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju BATCH +b2 chathistory #ops"))
					_ = conn.WriteMessage(websocket.TextMessage, []byte("@time=2026-12-10T09:30:00.000Z;msgid=m2;batch=b2 :carol!u@h PRIVMSG #ops :deploy done"))
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju BATCH -b2"))
				case strings.HasPrefix(raw, "CHATHISTORY AFTER #missing"):
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju FAIL CHATHISTORY INVALID_TARGET #missing :No such channel"))
				}
			}
		}
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	c := &WSClient{}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	since := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	snap, err := c.FetchSnapshot(ctx, wsURL, "alice", "secret", "alice", []string{"#ops", " ", "#missing"}, since)
	if err != nil {
		t.Fatalf("FetchSnapshot: %v", err)
	}
	if len(snap.Messages) != 1 || snap.Messages[0].MsgID != "m2" || snap.Messages[0].Target != "#ops" {
		t.Fatalf("unexpected messages: %+v", snap.Messages)
	}
	if len(snap.Buffers) != 2 {
		t.Fatalf("unexpected buffer count: %+v", snap.Buffers)
	}
	if snap.Buffers[0].Mention {
		t.Fatalf("did not expect mention in #ops: %+v", snap.Buffers[0])
	}
	if snap.Buffers[1].Name != "#missing" || snap.Buffers[1].Unread != 0 {
		t.Fatalf("unexpected #missing summary: %+v", snap.Buffers[1])
	}
}

func TestWSClientFetchSnapshotIgnoresUnsolicitedPRIVMSG(t *testing.T) {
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
					_ = conn.WriteMessage(websocket.TextMessage, []byte("@time=2026-12-10T09:59:00.000Z;msgid=live1 :dave!u@h PRIVMSG #random :unsolicited pre-batch"))
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju BATCH +b3 chathistory #even"))
					_ = conn.WriteMessage(websocket.TextMessage, []byte("@time=2026-12-10T10:00:00.000Z;msgid=live2 :eve!u@h PRIVMSG #other :alice look here"))
					_ = conn.WriteMessage(websocket.TextMessage, []byte("@time=2026-12-10T10:00:01.000Z;msgid=wrongb;batch=other :frank!u@h PRIVMSG #even :wrong batch"))
					_ = conn.WriteMessage(websocket.TextMessage, []byte("@time=2026-12-10T10:00:02.000Z;msgid=m3;batch=b3 :bob!u@h PRIVMSG #even :batched message"))
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju BATCH -b3"))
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
	if len(snap.Messages) != 1 || snap.Messages[0].MsgID != "m3" {
		t.Fatalf("expected only batched message m3, got: %+v", snap.Messages)
	}
	if len(snap.Buffers) != 1 || snap.Buffers[0].Unread != 1 || snap.Buffers[0].Mention || snap.Buffers[0].LastMessage != "<bob> batched message" {
		t.Fatalf("unexpected buffer summary: %+v", snap.Buffers)
	}
}

func TestWSClientMultilineCAPDraftAndOmitsBouncerNetworks(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	var gotCapReq string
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
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju CAP * LS * :multi-prefix sasl=PLAIN,EXTERNAL draft/chathistory"))
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju CAP * LS :server-time message-tags echo-message draft/read-marker soju.im/bouncer-networks"))
				case strings.HasPrefix(raw, "CAP REQ"):
					gotCapReq = raw
					caps := strings.TrimPrefix(raw, "CAP REQ :")
					if strings.Contains(caps, "soju.im/bouncer-networks") {
						_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju CAP * NAK :"+caps))
						return
					}
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju CAP * ACK :"+caps))
				case strings.HasPrefix(raw, "AUTHENTICATE PLAIN"):
					_ = conn.WriteMessage(websocket.TextMessage, []byte("AUTHENTICATE +"))
				case strings.HasPrefix(raw, "AUTHENTICATE "):
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju 903 alice :SASL ok"))
				case strings.HasPrefix(raw, "CAP END"):
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju 001 alice :Welcome to soju"))
				}
			}
		}
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	c := &WSClient{}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if err := c.VerifyLogin(ctx, wsURL, "alice", "secret", "alice"); err != nil {
		t.Fatalf("VerifyLogin: %v", err)
	}
	wantReq := "CAP REQ :sasl draft/chathistory server-time message-tags echo-message draft/read-marker"
	if gotCapReq != wantReq {
		t.Fatalf("CAP REQ mismatch:\ngot:  %q\nwant: %q", gotCapReq, wantReq)
	}
}

func TestWSClientCAPNAKAndMissingSASL(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	mode := "nak"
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
					if mode == "no-sasl" {
						_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju CAP * LS :chathistory server-time"))
					} else {
						_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju CAP * LS :sasl chathistory"))
					}
				case strings.HasPrefix(raw, "CAP REQ"):
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju CAP * NAK :sasl"))
				}
			}
		}
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	c := &WSClient{}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if err := c.VerifyLogin(ctx, wsURL, "alice", "secret", "alice"); err == nil {
		t.Fatal("expected CAP NAK error")
	}
	mode = "no-sasl"
	if err := c.VerifyLogin(ctx, wsURL, "alice", "secret", "alice"); err == nil {
		t.Fatal("expected missing SASL error")
	}
}

func TestWSClientFetchSnapshotEmptyTargetsFallback(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	failTargets := false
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
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju CAP * LS :sasl draft/chathistory server-time message-tags"))
				case strings.HasPrefix(raw, "CAP REQ"):
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju CAP * ACK :sasl draft/chathistory server-time message-tags"))
				case strings.HasPrefix(raw, "AUTHENTICATE PLAIN"):
					_ = conn.WriteMessage(websocket.TextMessage, []byte("AUTHENTICATE +"))
				case strings.HasPrefix(raw, "AUTHENTICATE "):
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju 903 alice :SASL ok"))
				case strings.HasPrefix(raw, "CAP END"):
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju 001 alice :Welcome to soju"))
				case raw == "CHATHISTORY TARGETS * * 10":
					if failTargets {
						_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju FAIL CHATHISTORY UNKNOWN_COMMAND :not supported"))
						continue
					}
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju BATCH +bt draft/chathistory-targets"))
					_ = conn.WriteMessage(websocket.TextMessage, []byte("@batch=bt :soju CHATHISTORY TARGET #even 2026-12-10T10:00:00.000Z"))
					_ = conn.WriteMessage(websocket.TextMessage, []byte("@batch=bt :soju CHATHISTORY TARGET bob 2026-12-10T10:01:00.000Z"))
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju BATCH -bt"))
				case strings.HasPrefix(raw, "CHATHISTORY LATEST #even"):
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju BATCH +b1 chathistory #even"))
					_ = conn.WriteMessage(websocket.TextMessage, []byte("@time=2026-12-10T10:00:00.000Z;msgid=m1;batch=b1 :carol!u@h PRIVMSG #even :hi channel"))
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju BATCH -b1"))
				case strings.HasPrefix(raw, "CHATHISTORY LATEST bob"):
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju BATCH +b2 chathistory bob"))
					_ = conn.WriteMessage(websocket.TextMessage, []byte("@time=2026-12-10T10:01:00.000Z;msgid=m2;batch=b2 :bob!u@h PRIVMSG alice :secret dm"))
					_ = conn.WriteMessage(websocket.TextMessage, []byte(":soju BATCH -b2"))
				}
			}
		}
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	c := &WSClient{}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	snap, err := c.FetchSnapshot(ctx, wsURL, "alice", "secret", "alice", nil, time.Time{})
	if err != nil {
		t.Fatalf("FetchSnapshot empty targets: %v", err)
	}
	if len(snap.Buffers) != 2 || len(snap.Messages) != 2 {
		t.Fatalf("expected 2 discovered buffers and 2 messages, got buffers=%+v msgs=%+v", snap.Buffers, snap.Messages)
	}

	failTargets = true
	emptySnap, err := c.FetchSnapshot(ctx, wsURL, "alice", "secret", "alice", nil, time.Time{})
	if err != nil {
		t.Fatalf("FetchSnapshot FAIL targets should return empty snapshot, got error: %v", err)
	}
	if len(emptySnap.Buffers) != 0 || len(emptySnap.Messages) != 0 {
		t.Fatalf("expected empty snapshot, got %+v", emptySnap)
	}
}

func TestWSClientRejectsIRCInjection(t *testing.T) {
	c := &WSClient{}
	ctx := context.Background()

	cases := []struct {
		name     string
		wsURL    string
		username string
		password string
		nick     string
		targets  []string
	}{
		{"username CRLF", "ws://127.0.0.1:1/ws", "alice\r\nQUIT", "pw", "alice", nil},
		{"username space", "ws://127.0.0.1:1/ws", "alice bob", "pw", "alice", nil},
		{"username nul", "ws://127.0.0.1:1/ws", "alice\x00", "pw", "alice", nil},
		{"nick colon", "ws://127.0.0.1:1/ws", "alice", "pw", ":alice", nil},
		{"nick CRLF", "ws://127.0.0.1:1/ws", "alice", "pw", "alice\nQUIT", nil},
		{"password nul", "ws://127.0.0.1:1/ws", "alice", "pw\x00bad", "alice", nil},
		{"wsURL CRLF", "ws://127.0.0.1:1/ws\r\n", "alice", "pw", "alice", nil},
		{"target CRLF", "ws://127.0.0.1:1/ws", "alice", "pw", "alice", []string{"#even\r\nQUIT"}},
		{"target space", "ws://127.0.0.1:1/ws", "alice", "pw", "alice", []string{"#even #other"}},
	}
	for _, tc := range cases {
		if err := c.VerifyLogin(ctx, tc.wsURL, tc.username, tc.password, tc.nick); err == nil && len(tc.targets) == 0 {
			t.Fatalf("%s: expected VerifyLogin error", tc.name)
		}
		if _, err := c.FetchSnapshot(ctx, tc.wsURL, tc.username, tc.password, tc.nick, tc.targets, time.Time{}); err == nil {
			t.Fatalf("%s: expected FetchSnapshot error", tc.name)
		}
	}
}
