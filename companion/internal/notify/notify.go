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

const maxSeenIDs = 200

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

func trimSeen(seen []string) []string {
	if len(seen) > maxSeenIDs {
		return seen[len(seen)-maxSeenIDs:]
	}
	return seen
}

// Detect identifies unread DMs and nick mentions from msgs, deduplicating against seenIDs.
func Detect(nick string, msgs []ircclient.ChatMessage, seenIDs []string) ([]Item, []string, time.Time) {
	if len(msgs) == 0 {
		return nil, append([]string(nil), trimSeen(seenIDs)...), time.Time{}
	}

	seen := make(map[string]struct{}, len(seenIDs))
	updatedSeen := append([]string(nil), seenIDs...)
	for _, id := range seenIDs {
		seen[id] = struct{}{}
	}

	var latest time.Time
	for _, m := range msgs {
		if m.Time.After(latest) {
			latest = m.Time
		}
	}
	if nick == "" {
		return nil, trimSeen(updatedSeen), latest
	}

	mentionRe := regexp.MustCompile(`(?i)(?:^|\W)` + regexp.QuoteMeta(nick) + `(?:$|\W)`)

	var items []Item
	for _, m := range msgs {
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
	return items, trimSeen(updatedSeen), latest
}
