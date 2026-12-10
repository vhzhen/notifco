package discord

import (
	"testing"

	"github.com/bwmarrin/discordgo"

	"github.com/vhzhen/notifco/internal/source"
	"github.com/vhzhen/notifco/internal/terms"
)

var f26w27 = []terms.Term{
	{Code: "1269", Name: "Fall 2026", Short: "F26", Current: true},
	{Code: "1271", Name: "Winter 2027", Short: "W27"},
}

func TestTermCommandRegistered(t *testing.T) {
	for _, c := range commands() {
		if c.Name != "term" {
			continue
		}
		if len(c.Options) != 1 || c.Options[0].Required || !c.Options[0].Autocomplete {
			t.Errorf("/term should take one optional autocompleted option: %+v", c.Options)
		}
		if len(c.Description) > 100 || len(c.Options[0].Description) > 100 {
			t.Error("description over Discord's 100-character limit")
		}
		return
	}
	t.Fatal("no term command registered")
}

func TestTermChoices(t *testing.T) {
	all := termChoices(f26w27, "")
	if len(all) != 3 {
		t.Fatalf("want default + 2 terms, got %d", len(all))
	}
	if all[0].Name != "Default" || all[0].Value != defaultChoice {
		t.Errorf("first choice = %+v, want plain Default", all[0])
	}
	// Newest first, with no tags after the name.
	if all[1].Name != "Winter 2027 (W27)" || all[2].Name != "Fall 2026 (F26)" {
		t.Errorf("choices = %q, %q", all[1].Name, all[2].Name)
	}

	w := termChoices(f26w27, "w2")
	if len(w) != 1 || w[0].Value != "1271" {
		t.Errorf("typing w2 should leave only Winter 2027: %+v", w)
	}
	if fall := termChoices(f26w27, "fall"); len(fall) != 1 || fall[0].Value != "1269" {
		t.Errorf("typing fall: %+v", fall)
	}
	// Every choice value must parse back as a term or be the default keyword.
	for _, c := range all {
		v := c.Value.(string)
		if _, ok := source.ParseTerm(v); !ok && !isDefaultKeyword(v) {
			t.Errorf("choice value %q cannot be submitted", v)
		}
	}
}

func TestTermView(t *testing.T) {
	v := termView(f26w27, "1271").embed
	if v.Title != "Selected Term: Winter 2027" {
		t.Errorf("title = %q", v.Title)
	}
	want := "**Available terms**\n`W27` Winter 2027\n`F26` Fall 2026"
	if v.Description != want {
		t.Errorf("description =\n%s\nwant\n%s", v.Description, want)
	}
	if v := termView(f26w27, "1269").embed; v.Title != "Selected Term: Fall 2026" {
		t.Errorf("title = %q", v.Title)
	}
}

func TestSearchPagerCarriesTerm(t *testing.T) {
	v := searchViewWith("math135", "Winter 2027", manySections(30), 0, viewOptions{Term: "1271"})
	found := false
	for _, id := range customIDs(v) {
		kind, key, _, ok := parsePagerID(id)
		if !ok || kind != "s" {
			continue
		}
		found = true
		if key != "1271:math135" {
			t.Errorf("pager key = %q, want 1271:math135", key)
		}
		if len(id) > maxCustomIDLen {
			t.Errorf("custom id too long: %q", id)
		}
	}
	if !found {
		t.Fatal("no search pager buttons")
	}
}

func customIDs(v view) []string {
	var out []string
	for _, c := range v.components {
		if row, ok := c.(discordgo.ActionsRow); ok {
			for _, b := range row.Components {
				if btn, ok := b.(discordgo.Button); ok {
					out = append(out, btn.CustomID)
				}
			}
		}
	}
	return out
}
