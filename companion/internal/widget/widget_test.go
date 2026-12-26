package widget

import (
	"strings"
	"testing"
	"unicode/utf8"

	"soju-evenhub/internal/ircclient"
)

func TestTruncateUTF8PreservesRunes(t *testing.T) {
	s := strings.Repeat("🔥", 200) // 800 bytes
	out := TruncateUTF8(s, MaxContainerBytes)
	if len(out) > MaxContainerBytes {
		t.Fatalf("exceeded byte limit: %d", len(out))
	}
	if !utf8.ValidString(out) {
		t.Fatalf("output is not valid UTF-8")
	}
	if !strings.HasSuffix(out, "...") {
		t.Fatalf("expected ellipsis suffix: %q", out[len(out)-6:])
	}
}

func TestTruncateUTF8EdgeCases(t *testing.T) {
	if got := TruncateUTF8("hello", 10); got != "hello" {
		t.Fatalf("expected unchanged string, got %q", got)
	}
	if got := TruncateUTF8("🔥", 2); len(got) > 2 || !utf8.ValidString(got) {
		t.Fatalf("expected valid UTF-8 <= 2 bytes, got %q (%d bytes)", got, len(got))
	}
	if got := TruncateUTF8("hello", 0); got != "" {
		t.Fatalf("expected empty string for maxBytes=0, got %q", got)
	}
	if got := TruncateUTF8("hello", -5); got != "" {
		t.Fatalf("expected empty string for negative maxBytes, got %q", got)
	}
	// Exact boundary around multibyte rune: "a" (1) + "🔥" (4) = 5 bytes, maxBytes=6 -> fits
	if got := TruncateUTF8("a🔥", 6); got != "a🔥" {
		t.Fatalf("expected unchanged string at <= maxBytes, got %q", got)
	}
	// "a🔥b" = 6 bytes, maxBytes=5 -> limit=2, only "a" fits before "..."
	if got := TruncateUTF8("a🔥b", 5); got != "a..." || !utf8.ValidString(got) {
		t.Fatalf("expected \"a...\", got %q", got)
	}
}

func TestBuildWidgetPayload(t *testing.T) {
	snap := &ircclient.Snapshot{
		Buffers: []ircclient.BufferSummary{
			{Name: "#even", Unread: 2, Mention: true, LastMessage: "<alice> build is green"},
			{Name: "#ops", Unread: 1, LastMessage: "<bob> deploy done"},
			{Name: "#general", Unread: 0},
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
	if !strings.Contains(p.Summary, "#even") && !strings.Contains(p.Summary, "#ops") {
		t.Fatalf("unexpected summary: %q", p.Summary)
	}
	if p.Summary != "#ops <bob> deploy done" {
		t.Fatalf("expected latest message in summary, got %q", p.Summary)
	}
	if !strings.Contains(p.Channels, "[2*] #even") || !strings.Contains(p.Channels, "[1] #ops") || !strings.Contains(p.Channels, "#general") {
		t.Fatalf("unexpected channels: %q", p.Channels)
	}
	if !strings.Contains(p.Latest, "#even <alice> build is green") || !strings.Contains(p.Latest, "#ops <bob> deploy done") {
		t.Fatalf("unexpected latest: %q", p.Latest)
	}
}

func TestBuildChannelBoundary(t *testing.T) {
	const prefix = "[2*] #a  "
	name := strings.Repeat("x", MaxContainerBytes-len(prefix)-len("🌳"))
	snap := &ircclient.Snapshot{Buffers: []ircclient.BufferSummary{
		{Name: "#a", Unread: 2, Mention: true},
		{Name: name + "🌳"},
	}}
	if got := Build(snap).Channels; got != prefix+name+"🌳" {
		t.Fatalf("exact fit changed: %q", got)
	}

	snap.Buffers = append(snap.Buffers,
		ircclient.BufferSummary{Name: "#hidden", Unread: 3},
		ircclient.BufferSummary{Name: "#last", Unread: 7, Mention: true},
	)
	p := Build(snap)
	if p.Channels != prefix+name+"..." || p.Header != "IRC · 12 unread" {
		t.Fatalf("unexpected overflow: %+v", p)
	}
}

func TestBuildWidgetPayloadEmptyAndBounds(t *testing.T) {
	empty := Build(nil)
	if empty.Header != "IRC · 0 unread" || empty.Summary != "No recent messages" || empty.Channels != "No pinned channels" || empty.Latest != "" {
		t.Fatalf("unexpected empty payload: %+v", empty)
	}

	// Overlong fields and >5 messages
	longText := strings.Repeat("🚀", 200)
	var msgs []ircclient.ChatMessage
	for i := 0; i < 8; i++ {
		msgs = append(msgs, ircclient.ChatMessage{
			Target: "#even",
			Sender: "alice",
			Text:   longText,
		})
	}
	var bufs []ircclient.BufferSummary
	for i := 0; i < 40; i++ {
		bufs = append(bufs, ircclient.BufferSummary{Name: "#channel-with-long-name-" + strings.Repeat("x", 15), Unread: 1})
	}
	p := Build(&ircclient.Snapshot{Buffers: bufs, Messages: msgs})
	for name, val := range map[string]string{
		"Header":   p.Header,
		"Summary":  p.Summary,
		"Channels": p.Channels,
		"Latest":   p.Latest,
	} {
		if len(val) > MaxContainerBytes {
			t.Fatalf("%s exceeded %d bytes: %d", name, MaxContainerBytes, len(val))
		}
		if !utf8.ValidString(val) {
			t.Fatalf("%s is not valid UTF-8", name)
		}
	}
	if strings.Count(p.Latest, "\n") > 4 {
		t.Fatalf("expected at most 5 lines in Latest, got %d newlines", strings.Count(p.Latest, "\n"))
	}
}
