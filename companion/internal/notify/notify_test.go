package notify

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"soju-evenhub/internal/ircclient"
)

func TestDetectEmptySnapshot(t *testing.T) {
	for _, ids := range [][]string{nil, {}} {
		items, seen, latest := Detect("alice", nil, ids)
		if items != nil || seen != nil || !latest.IsZero() {
			t.Fatalf("expected nil items, nil IDs and zero time, got %v, %v, %v", items, seen, latest)
		}
	}

	for _, n := range []int{1, maxSeenIDs, maxSeenIDs + 1} {
		ids := make([]string, n)
		for i := range ids {
			ids[i] = fmt.Sprint(i)
		}
		items, seen, latest := Detect("alice", []ircclient.ChatMessage{}, ids)
		want := ids[max(0, n-maxSeenIDs):]
		if items != nil || !latest.IsZero() || !slices.Equal(seen, want) {
			t.Fatalf("unexpected empty snapshot result for %d IDs: %v, %v, %v", n, items, seen, latest)
		}
		seen[0] = "changed"
		if want[0] == "changed" {
			t.Fatalf("returned IDs alias input for %d IDs", n)
		}
	}
}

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
	if items[0].ID != "m1" || items[0].Title != "#even · bob" {
		t.Fatalf("unexpected first item: %+v", items[0])
	}
	if items[1].ID != "m4" || items[1].Title != "DM · dave" {
		t.Fatalf("unexpected second item: %+v", items[1])
	}
	if !latest.Equal(t0.Add(3 * time.Second)) {
		t.Fatalf("unexpected latest time: %v", latest)
	}
	if len(seen) < 3 {
		t.Fatalf("expected seen IDs updated: %+v", seen)
	}
}

func TestDetectDMsBeforeChannelMentions(t *testing.T) {
	now := time.Unix(100, 0)
	msgs := []ircclient.ChatMessage{
		{MsgID: "dm", Target: "ALICE", Sender: "bob", Text: "hello", Time: now},
		{MsgID: "self", Target: "alice", Sender: "Alice", Time: now.Add(time.Second)},
		{MsgID: "miss", Target: "#room", Sender: "bob", Text: "malice", Time: now},
		{MsgID: "hit", Target: "#room", Sender: "carol", Text: "Alice!", Time: now},
		{MsgID: "dm", Target: "alice", Sender: "bob", Text: "hello", Time: now},
	}
	want := []Item{
		{ID: "dm", Title: "DM · bob", Body: "hello", Timestamp: now},
		{ID: "hit", Title: "#room · carol", Body: "Alice!", Timestamp: now},
	}
	items, seen, latest := Detect("alice", msgs[:2], nil)
	if !slices.Equal(items, want[:1]) || !slices.Equal(seen, []string{"dm"}) || !latest.Equal(msgs[1].Time) {
		t.Fatalf("direct: items=%v seen=%v latest=%v", items, seen, latest)
	}
	items, seen, latest = Detect("alice", msgs, nil)
	if !slices.Equal(items, want) || !slices.Equal(seen, []string{"dm", "hit"}) || !latest.Equal(msgs[1].Time) {
		t.Fatalf("mixed: items=%v seen=%v latest=%v", items, seen, latest)
	}
}

func TestDetectEdgeCases(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)

	// Empty nick should not match anything
	items, _, _ := Detect("", []ircclient.ChatMessage{
		{MsgID: "m1", Target: "#even", Sender: "bob", Text: "hello world", Time: t0},
	}, nil)
	if len(items) != 0 {
		t.Fatalf("expected 0 items for empty nick, got %+v", items)
	}

	// Fallback hash key when MsgID is empty + case-insensitive nick & DM target
	noIDMsgs := []ircclient.ChatMessage{
		{Target: "#even", Sender: "bob", Text: "Hey ALICE!", Time: t0},
		{Target: "#even", Sender: "bob", Text: "Hey ALICE!", Time: t0},
		{Target: "ALICE", Sender: "dave", Text: "ping", Time: t0.Add(time.Second)},
	}
	items, seen, _ := Detect("alice", noIDMsgs, nil)
	if len(items) != 2 {
		t.Fatalf("expected 2 items (with fallback dedup), got %d: %+v", len(items), items)
	}
	if len(seen) != 2 {
		t.Fatalf("expected 2 seen IDs, got %d: %+v", len(seen), seen)
	}
	if items[0].ID == "" || items[1].ID == "" {
		t.Fatalf("expected non-empty generated IDs: %+v", items)
	}

	// Seen IDs cap at 200
	var oldSeen []string
	for i := 0; i < 205; i++ {
		oldSeen = append(oldSeen, fmt.Sprintf("old-%d", i))
	}
	_, cappedSeen, _ := Detect("alice", []ircclient.ChatMessage{
		{MsgID: "new1", Target: "alice", Sender: "bob", Text: "hi", Time: t0},
	}, oldSeen)
	if len(cappedSeen) != 200 {
		t.Fatalf("expected seen IDs capped at 200, got %d", len(cappedSeen))
	}
	if cappedSeen[len(cappedSeen)-1] != "new1" {
		t.Fatalf("expected newest ID retained at tail, got %q", cappedSeen[len(cappedSeen)-1])
	}

	// Nick with non-word characters (e.g. brackets)
	bracketItems, _, _ := Detect("[alice]", []ircclient.ChatMessage{
		{MsgID: "b1", Target: "#even", Sender: "bob", Text: "hey [alice]: look", Time: t0},
	}, nil)
	if len(bracketItems) != 1 || bracketItems[0].ID != "b1" {
		t.Fatalf("expected bracket nick mention match, got %+v", bracketItems)
	}
}
