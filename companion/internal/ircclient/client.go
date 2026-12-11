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
					if len(m.Params) >= 3 && m.Params[2] == "*" {
						continue
					}
					_ = send("CAP REQ :sasl chathistory server-time message-tags")
				} else if len(m.Params) >= 2 && m.Params[1] == "ACK" {
					_ = send("AUTHENTICATE PLAIN")
				} else if len(m.Params) >= 2 && m.Params[1] == "NAK" {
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
	_ = conn.WriteMessage(websocket.TextMessage, []byte("QUIT :verified\r\n"))
	return conn.Close()
}

func (c *WSClient) FetchSnapshot(ctx context.Context, wsURL, username, password, nick string, targets []string, since time.Time) (*Snapshot, error) {
	conn, err := c.connectAndAuth(ctx, wsURL, username, password, nick)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	if nick == "" {
		nick = username
	}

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
						_ = conn.WriteMessage(websocket.TextMessage, []byte("PONG :"+m.Params[0]+"\r\n"))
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
				case "FAIL":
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
