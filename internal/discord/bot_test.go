package discord

import (
	"strings"
	"testing"

	"github.com/vhzhen/notifco/internal/store"
)

func TestUnwatchAllCommandRegistered(t *testing.T) {
	var found bool
	for _, c := range commands() {
		switch c.Name {
		case "unwatchall":
			found = true
			if len(c.Options) != 0 {
				t.Errorf("/unwatchall should take no options, has %d", len(c.Options))
			}
			if c.Description == "" || len(c.Description) > 100 {
				t.Errorf("/unwatchall description empty or over Discord's 100-character limit: %q", c.Description)
			}
		case "unwatch":
			if strings.Contains(strings.ToLower(c.Description), "all") {
				t.Errorf("/unwatch description still mentions the old all keyword: %q", c.Description)
			}
		}
	}
	if !found {
		t.Fatal("no unwatchall command registered")
	}
}

func TestHelpCommandRegistered(t *testing.T) {
	for _, c := range commands() {
		if c.Name != "help" {
			continue
		}
		if len(c.Options) != 0 {
			t.Errorf("/help should take no options, has %d", len(c.Options))
		}
		if c.Description == "" || len(c.Description) > 100 {
			t.Errorf("/help description empty or over Discord's 100-character limit: %q", c.Description)
		}
		return
	}
	t.Fatal("no help command registered")
}

func TestHelpView(t *testing.T) {
	e := helpView().embed
	if e.Title != "notifco Help" {
		t.Errorf("title = %q, want notifco Help", e.Title)
	}
	if e.Description != "Search UW courses and get notified when a full section opens." {
		t.Errorf("description = %q", e.Description)
	}
	if e.Color != colorNeutral {
		t.Errorf("color = %#x, want %#x", e.Color, colorNeutral)
	}

	wantFields := []struct{ name, value string }{
		{"Find courses", "`/search MATH 135`\nShow sections and seat counts.\n\n`/term W27`\nChoose a different term."},
		{"Get seat alerts", "`/watch MATH 135 LEC 002`\nAlert me when this section opens."},
		{"Manage watches", "`/watchlist`\nShow everything I am watching.\n\n`/unwatch MATH 135`\nStop watching a course.\n\n`/unwatchall`\nStop watching everything."},
		{"Other", "`/help`\nShow this command list."},
	}
	if len(e.Fields) != len(wantFields) {
		t.Fatalf("got %d fields, want %d", len(e.Fields), len(wantFields))
	}
	for i, want := range wantFields {
		if e.Fields[i].Name != want.name || e.Fields[i].Value != want.value {
			t.Errorf("field %d = %+v, want name %q value %q", i, e.Fields[i], want.name, want.value)
		}
		if len(e.Fields[i].Name) > 256 || len(e.Fields[i].Value) > 1024 {
			t.Errorf("field %d exceeds Discord limits: %+v", i, e.Fields[i])
		}
	}
	if e.Footer == nil || e.Footer.Text != "Command replies are private to you." {
		t.Errorf("footer = %+v", e.Footer)
	}
}

func TestUnwatchAllView(t *testing.T) {
	if e := unwatchAllView(0, 0).embed; !strings.Contains(e.Description, "weren't watching anything") {
		t.Errorf("empty result not explained: %+v", e)
	}
	e := unwatchAllView(3, 2).embed
	if !strings.Contains(e.Description, "3 sections") || !strings.Contains(e.Description, "2 courses") {
		t.Errorf("counts missing from confirmation: %q", e.Description)
	}
	if e := unwatchAllView(1, 1).embed; !strings.Contains(e.Description, "**1 section**") ||
		!strings.Contains(e.Description, "1 course") || strings.Contains(e.Description, "1 courses") {
		t.Errorf("singular counts wrong: %q", e.Description)
	}
}

func TestWatchlistFooterMentionsUnwatchAll(t *testing.T) {
	items := []store.WatchItem{{Section: sec("LEC", "LEC 001", 100, 100)}}
	desc := watchlistView(items, map[string]string{"1269": "Fall 2026"}, 0).embed.Description
	if !strings.Contains(desc, "/unwatchall") {
		t.Errorf("watchlist footer does not mention /unwatchall:\n%s", desc)
	}
}
