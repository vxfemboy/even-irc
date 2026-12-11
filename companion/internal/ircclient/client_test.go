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
