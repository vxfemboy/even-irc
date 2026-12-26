package ircclient

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/gorilla/websocket"
)

func hasControlBytes(s string) bool {
	return strings.ContainsAny(s, "\r\n\x00")
}

func sanitizeSingleLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == 0 {
			return -1
		}
		return r
	}, s)
}

// IsValidToken reports whether s is a single non-empty IRC parameter token without control chars, whitespace, or a leading ':'.
func IsValidToken(s string) bool {
	if s == "" || strings.HasPrefix(s, ":") {
		return false
	}
	for _, r := range s {
		if r == 0 || r == '\r' || r == '\n' || unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

func validateConnArgs(wsURL, username, password, nick string) (string, error) {
	if wsURL == "" || hasControlBytes(wsURL) {
		return "", errors.New("invalid WebSocket URL")
	}
	if !IsValidToken(username) {
		return "", errors.New("invalid IRC username")
	}
	if nick == "" {
		nick = username
	}
	if !IsValidToken(nick) {
		return "", errors.New("invalid IRC nick")
	}
	if hasControlBytes(password) {
		return "", errors.New("invalid IRC password")
	}
	return nick, nil
}

func selectSupportedCaps(advertised map[string]bool) []string {
	var req []string
	if advertised["sasl"] {
		req = append(req, "sasl")
	}
	if advertised["chathistory"] {
		req = append(req, "chathistory")
	} else if advertised["draft/chathistory"] {
		req = append(req, "draft/chathistory")
	}
	if advertised["server-time"] {
		req = append(req, "server-time")
	}
	if advertised["message-tags"] {
		req = append(req, "message-tags")
	}
	if advertised["echo-message"] {
		req = append(req, "echo-message")
	}
	if advertised["read-marker"] {
		req = append(req, "read-marker")
	} else if advertised["draft/read-marker"] {
		req = append(req, "draft/read-marker")
	}
	return req
}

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

func closeOnCancel(ctx context.Context, conn *websocket.Conn) func() bool {
	// A context deadline alone does not interrupt a blocked read on early cancellation.
	return context.AfterFunc(ctx, func() { conn.Close() })
}

func (c *WSClient) connectAndAuth(ctx context.Context, wsURL, username, password, nick string) (*websocket.Conn, error) {
	validNick, err := validateConnArgs(wsURL, username, password, nick)
	if err != nil {
		return nil, err
	}
	nick = validNick

	dialer := websocket.Dialer{Subprotocols: []string{"text.ircv3.net"}}
	conn, _, err := dialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		return nil, err
	}
	defer closeOnCancel(ctx, conn)()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetReadDeadline(deadline)
		_ = conn.SetWriteDeadline(deadline)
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

	advertisedCaps := map[string]bool{}
	ackedCaps := map[string]bool{}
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
					_ = send("PONG :" + sanitizeSingleLine(m.Params[0]))
				}
			case "CAP":
				if len(m.Params) < 2 {
					continue
				}
				sub := strings.ToUpper(m.Params[1])
				switch sub {
				case "LS":
					isMultiline := len(m.Params) >= 3 && m.Params[2] == "*"
					capList := ""
					if isMultiline {
						if len(m.Params) >= 4 {
							capList = m.Params[3]
						}
					} else if len(m.Params) >= 3 {
						capList = m.Params[2]
					}
					for _, tok := range strings.Fields(capList) {
						name, _, _ := strings.Cut(tok, "=")
						if name != "" {
							advertisedCaps[name] = true
						}
					}
					if isMultiline {
						continue
					}
					if !advertisedCaps["sasl"] {
						conn.Close()
						return nil, errors.New("soju server does not advertise SASL")
					}
					reqCaps := selectSupportedCaps(advertisedCaps)
					_ = send("CAP REQ :" + strings.Join(reqCaps, " "))
				case "ACK":
					isMultiline := len(m.Params) >= 3 && m.Params[2] == "*"
					capList := ""
					if isMultiline {
						if len(m.Params) >= 4 {
							capList = m.Params[3]
						}
					} else if len(m.Params) >= 3 {
						capList = m.Params[2]
					}
					for _, tok := range strings.Fields(capList) {
						if tok != "" {
							ackedCaps[tok] = true
						}
					}
					if isMultiline {
						continue
					}
					if !ackedCaps["sasl"] {
						conn.Close()
						return nil, errors.New("soju rejected SASL capability")
					}
					_ = send("AUTHENTICATE PLAIN")
				case "NAK":
					conn.Close()
					return nil, errors.New("soju CAP negotiation failed")
				}
			case "AUTHENTICATE":
				if len(m.Params) > 0 && m.Params[0] == "+" {
					_ = send("AUTHENTICATE " + saslPayload)
				}
			case "903":
				_ = send("CAP END")
			case "902", "904", "905", "464":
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
	defer closeOnCancel(ctx, conn)()
	_ = conn.WriteMessage(websocket.TextMessage, []byte("QUIT :verified\r\n"))
	return conn.Close()
}

func discoverTargets(conn *websocket.Conn) ([]string, error) {
	if err := conn.WriteMessage(websocket.TextMessage, []byte("CHATHISTORY TARGETS * * 10\r\n")); err != nil {
		return nil, err
	}
	var batchID string
	var discovered []string
	seen := map[string]bool{}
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
					_ = conn.WriteMessage(websocket.TextMessage, []byte("PONG :"+sanitizeSingleLine(m.Params[0])+"\r\n"))
				}
			case "BATCH":
				if len(m.Params) > 0 && strings.HasPrefix(m.Params[0], "+") {
					batchID = m.Params[0][1:]
				} else if len(m.Params) > 0 && strings.HasPrefix(m.Params[0], "-") && batchID != "" && m.Params[0][1:] == batchID {
					done = true
				}
			case "CHATHISTORY":
				if len(m.Params) >= 2 && strings.EqualFold(m.Params[0], "TARGET") {
					if batchID == "" || m.Tags["batch"] == batchID {
						tgt := strings.TrimSpace(m.Params[1])
						if IsValidToken(tgt) && !seen[tgt] {
							seen[tgt] = true
							discovered = append(discovered, tgt)
						}
					}
				}
			case "FAIL", "421":
				done = true
			}
		}
	}
	return discovered, nil
}

func (c *WSClient) FetchSnapshot(ctx context.Context, wsURL, username, password, nick string, targets []string, since time.Time) (*Snapshot, error) {
	var cleanTargets []string
	for _, rawTarget := range targets {
		if hasControlBytes(rawTarget) {
			return nil, errors.New("invalid IRC target")
		}
		target := strings.TrimSpace(rawTarget)
		if target == "" {
			continue
		}
		if !IsValidToken(target) {
			return nil, fmt.Errorf("invalid IRC target: %q", target)
		}
		cleanTargets = append(cleanTargets, target)
	}

	conn, err := c.connectAndAuth(ctx, wsURL, username, password, nick)
	if err != nil {
		return nil, err
	}
	defer closeOnCancel(ctx, conn)()
	defer conn.Close()

	if nick == "" {
		nick = username
	}

	if len(cleanTargets) == 0 {
		discovered, err := discoverTargets(conn)
		if err != nil {
			return nil, err
		}
		cleanTargets = discovered
	}

	snap := &Snapshot{}
	for _, target := range cleanTargets {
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
		mention := false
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
						_ = conn.WriteMessage(websocket.TextMessage, []byte("PONG :"+sanitizeSingleLine(m.Params[0])+"\r\n"))
					}
				case "BATCH":
					if len(m.Params) > 0 && strings.HasPrefix(m.Params[0], "+") {
						batchID = m.Params[0][1:]
					} else if len(m.Params) > 0 && strings.HasPrefix(m.Params[0], "-") && batchID != "" && m.Params[0][1:] == batchID {
						done = true
					}
				case "PRIVMSG":
					if batchID != "" && m.Tags["batch"] == batchID && len(m.Params) >= 2 {
						ts, _ := time.Parse(time.RFC3339Nano, m.Tags["time"])
						cm := ChatMessage{
							MsgID:  m.Tags["msgid"],
							Target: m.Params[0],
							Sender: PrefixNick(m.Prefix),
							Text:   m.Params[1],
							Time:   ts,
						}
						if nick != "" && strings.Contains(strings.ToLower(cm.Text), strings.ToLower(nick)) {
							mention = true
						}
						targetMsgs = append(targetMsgs, cm)
						snap.Messages = append(snap.Messages, cm)
					}
				case "FAIL", "421":
					done = true
				}
			}
		}
		summary := BufferSummary{Name: target, Unread: len(targetMsgs), Mention: mention}
		if len(targetMsgs) > 0 {
			last := targetMsgs[len(targetMsgs)-1]
			summary.LastMessage = fmt.Sprintf("<%s> %s", last.Sender, last.Text)
		}
		snap.Buffers = append(snap.Buffers, summary)
	}
	_ = conn.WriteMessage(websocket.TextMessage, []byte("QUIT :done\r\n"))
	return snap, nil
}
