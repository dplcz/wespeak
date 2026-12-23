package store

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestChatHistoryPrefsPersistenceAndDefaults(t *testing.T) {
	if got := DefaultGUIPrefs().ChatHistoryLimit; got != DefaultChatHistoryLimit {
		t.Fatalf("default ChatHistoryLimit = %d, want %d", got, DefaultChatHistoryLimit)
	}

	// Legacy prefs JSON without chatHistoryLimit inherits DefaultChatHistoryLimit.
	dir := t.TempDir()
	legacy := []byte(`{"prefsVersion":2,"themeMode":"dark"}`)
	if err := os.WriteFile(filepath.Join(dir, prefsFileName), legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded := LoadGUIPrefs(dir)
	if loaded.ChatHistoryLimit != DefaultChatHistoryLimit {
		t.Fatalf("legacy load ChatHistoryLimit = %d, want %d", loaded.ChatHistoryLimit, DefaultChatHistoryLimit)
	}

	// Explicit 0 stays 0 (disabled).
	loaded.ChatHistoryLimit = 0
	if err := SaveGUIPrefs(dir, loaded); err != nil {
		t.Fatal(err)
	}
	if got := LoadGUIPrefs(dir).ChatHistoryLimit; got != 0 {
		t.Fatalf("saved 0 ChatHistoryLimit loaded as %d, want 0", got)
	}

	// Negative resets to default; above max clamps to MaxChatHistoryLimit.
	loaded.ChatHistoryLimit = -5
	if err := SaveGUIPrefs(dir, loaded); err != nil {
		t.Fatal(err)
	}
	if got := LoadGUIPrefs(dir).ChatHistoryLimit; got != DefaultChatHistoryLimit {
		t.Fatalf("negative ChatHistoryLimit loaded as %d, want %d", got, DefaultChatHistoryLimit)
	}

	loaded.ChatHistoryLimit = MaxChatHistoryLimit + 99
	if err := SaveGUIPrefs(dir, loaded); err != nil {
		t.Fatal(err)
	}
	if got := LoadGUIPrefs(dir).ChatHistoryLimit; got != MaxChatHistoryLimit {
		t.Fatalf("over-max ChatHistoryLimit loaded as %d, want %d", got, MaxChatHistoryLimit)
	}
}

func TestChatTabSentHistoryRecordAndRecent(t *testing.T) {
	tab := &ChatTab{}

	// Consecutive duplicates are skipped, yet SentRevision increments so UI resets.
	tab.RecordSentMessage("first", 3)
	rev1 := tab.SentRevision
	tab.RecordSentMessage("first", 3)
	if tab.SentRevision == rev1 {
		t.Fatal("expected SentRevision to increment on duplicate send")
	}
	if !slices.Equal(tab.SentHistory, []string{"first"}) {
		t.Fatalf("SentHistory = %v, want [first]", tab.SentHistory)
	}

	// Non-consecutive duplicates are preserved, and oldest items trim beyond limit.
	tab.RecordSentMessage("second", 3)
	tab.RecordSentMessage("first", 3)
	tab.RecordSentMessage("third", 3)
	want := []string{"second", "first", "third"}
	if !slices.Equal(tab.SentHistory, want) {
		t.Fatalf("SentHistory = %v, want %v", tab.SentHistory, want)
	}

	// RecentSentMessages slices without mutating stored history.
	if got := tab.RecentSentMessages(2); !slices.Equal(got, []string{"first", "third"}) {
		t.Fatalf("RecentSentMessages(2) = %v, want [first third]", got)
	}
	if len(tab.SentHistory) != 3 {
		t.Fatalf("RecentSentMessages mutated SentHistory: %v", tab.SentHistory)
	}

	// Limit <= 0 clears history and returns nil.
	if got := tab.RecentSentMessages(0); got != nil {
		t.Fatalf("RecentSentMessages(0) = %v, want nil", got)
	}
	tab.RecordSentMessage("ignored", 0)
	if len(tab.SentHistory) != 0 {
		t.Fatalf("RecordSentMessage with limit 0 left %v", tab.SentHistory)
	}
}
