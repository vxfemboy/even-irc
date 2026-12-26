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

// TruncateUTF8 bounds s to at most maxBytes without splitting multibyte UTF-8 runes.
func TruncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	suffix := ""
	limit := maxBytes
	if maxBytes > 3 {
		suffix = "..."
		limit = maxBytes - 3
	}
	i := 0
	for i < len(s) {
		_, size := utf8.DecodeRuneInString(s[i:])
		if i+size > limit {
			break
		}
		i += size
	}
	return s[:i] + suffix
}

// Build formats an IRC snapshot into a dashboard widget payload with each container <= 512 UTF-8 bytes.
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
	var channelList strings.Builder
	for i, b := range snap.Buffers {
		totalUnread += b.Unread
		// Keep the first overflow so TruncateUTF8 can distinguish an exact fit.
		if i > 0 && channelList.Len() <= MaxContainerBytes {
			channelList.WriteString("  ")
		}
		if channelList.Len() > MaxContainerBytes {
			continue
		}
		if b.Unread > 0 && b.Mention {
			fmt.Fprintf(&channelList, "[%d*] %s", b.Unread, b.Name)
		} else if b.Unread > 0 {
			fmt.Fprintf(&channelList, "[%d] %s", b.Unread, b.Name)
		} else {
			channelList.WriteString(b.Name)
		}
	}
	channels := "No pinned channels"
	if len(snap.Buffers) > 0 {
		channels = channelList.String()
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
		Channels: TruncateUTF8(channels, MaxContainerBytes),
		Latest:   TruncateUTF8(strings.Join(latestLines, "\n"), MaxContainerBytes),
	}
}
