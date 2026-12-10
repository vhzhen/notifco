package discord

import (
	"context"
	"fmt"
	"strings"

	"github.com/bwmarrin/discordgo"

	"github.com/vhzhen/notifco/internal/source"
	"github.com/vhzhen/notifco/internal/terms"
)

// TermCatalog says which terms users may pick and which one they get by
// default. Implemented by *terms.Resolver.
type TermCatalog interface {
	Available() []terms.Term
	IsAvailable(source.TermCode) bool
	Default() source.TermCode
}

// defaultChoice is the /term value that clears a user's pick.
const defaultChoice = "default"

func isDefaultKeyword(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case defaultChoice, "auto", "reset", "newest", "latest":
		return true
	}
	return false
}

func termCommand() *discordgo.ApplicationCommand {
	return &discordgo.ApplicationCommand{
		Name:        "term",
		Description: "Pick which term /search and /watch use (your watchlist covers every term)",
		Options: []*discordgo.ApplicationCommandOption{{
			Name: "term",
			// Discord rejects an empty option description (1-100 characters),
			// so this is as close to blank as it allows.
			Description:  "Optional",
			Type:         discordgo.ApplicationCommandOptionString,
			Required:     false,
			Autocomplete: true,
		}},
	}
}

// defaultTerm is the term for a user who has not picked one.
func (b *Bot) defaultTerm() source.TermCode {
	if b.opts.Terms != nil {
		if d := b.opts.Terms.Default(); d != "" {
			return d
		}
	}
	return b.opts.Term
}

// termAvailable reports whether a term may be searched right now.
func (b *Bot) termAvailable(t source.TermCode) bool {
	if b.opts.Terms != nil {
		return b.opts.Terms.IsAvailable(t)
	}
	return t == b.opts.Term
}

// availableTerms lists the selectable terms, current first.
func (b *Bot) availableTerms(ctx context.Context) []terms.Term {
	if b.opts.Terms != nil {
		if ts := b.opts.Terms.Available(); len(ts) > 0 {
			return ts
		}
	}
	if b.opts.Term == "" {
		return nil
	}
	return []terms.Term{{
		Code: b.opts.Term, Name: b.termName(ctx, b.opts.Term),
		Short: source.ShortTermName(b.opts.Term), Current: true,
	}}
}

// userTerm is the term a user's /search, /watch and /unwatch act on: their
// /term pick while it is still published, otherwise the default. A pick for a
// term that has since ended falls back silently rather than strand them.
func (b *Bot) userTerm(ctx context.Context, discordUserID string) source.TermCode {
	if b.opts.Store != nil && discordUserID != "" {
		sel, err := b.opts.Store.SelectedTerm(ctx, discordUserID)
		if err != nil {
			b.log.Warn("selected term lookup failed; using default", "err", err)
		} else if sel != "" && b.termAvailable(source.TermCode(sel)) {
			return source.TermCode(sel)
		}
	}
	return b.defaultTerm()
}

// --- /term ------------------------------------------------------------------

func (b *Bot) cmdTerm(
	ctx context.Context, i *discordgo.InteractionCreate, data discordgo.ApplicationCommandInteractionData,
) (view, error) {
	input := strings.TrimSpace(optString(data.Options, "term"))
	discordID := interactionUserID(i)
	avail := b.availableTerms(ctx)

	if input == "" {
		return termView(avail, b.userTerm(ctx, discordID)), nil
	}

	if isDefaultKeyword(input) {
		userID, err := b.opts.Store.UpsertUser(ctx, discordID)
		if err != nil {
			return view{}, err
		}
		if err := b.opts.Store.SetSelectedTerm(ctx, userID, ""); err != nil {
			return view{}, err
		}
		return termView(avail, b.defaultTerm()), nil
	}

	code, ok := source.ParseTerm(input)
	if !ok {
		return noticeView(colorWarn, "I don't recognise that term",
			fmt.Sprintf("“%s” isn't a term. Try `/term W27` or `/term Fall 2026`.\n\n%s",
				truncateRunes(input, 40), termList(avail))), nil
	}
	if !b.termAvailable(code) {
		return noticeView(colorWarn, source.FallbackTermName(code)+" isn't available",
			fmt.Sprintf("UW hasn't published a schedule for %s, or it has ended.\n\n%s",
				b.termName(ctx, code), termList(avail))), nil
	}

	userID, err := b.opts.Store.UpsertUser(ctx, discordID)
	if err != nil {
		return view{}, err
	}
	if err := b.opts.Store.SetSelectedTerm(ctx, userID, string(code)); err != nil {
		return view{}, err
	}
	return termView(avail, code), nil
}

// termChoices builds /term autocomplete: the default option, then every
// published term matching what has been typed, newest first.
func termChoices(avail []terms.Term, typed string) []*discordgo.ApplicationCommandOptionChoice {
	q := strings.ToLower(strings.TrimSpace(typed))
	var out []*discordgo.ApplicationCommandOptionChoice

	if q == "" || strings.HasPrefix(defaultChoice, q) {
		out = append(out, &discordgo.ApplicationCommandOptionChoice{
			Name:  "Default",
			Value: defaultChoice,
		})
	}
	for k := len(avail) - 1; k >= 0; k-- {
		t := avail[k]
		hay := strings.ToLower(t.Name + " " + t.Short + " " + string(t.Code))
		if q != "" && !strings.Contains(hay, q) {
			continue
		}
		out = append(out, &discordgo.ApplicationCommandOptionChoice{
			Name:  truncateRunes(t.Name+" ("+t.Short+")", maxChoiceName),
			Value: string(t.Code),
		})
	}
	if len(out) > 25 {
		out = out[:25]
	}
	return out
}

// termList renders the available terms, newest first.
func termList(avail []terms.Term) string {
	var sb strings.Builder
	sb.WriteString("**Available terms**\n")
	for k := len(avail) - 1; k >= 0; k-- {
		t := avail[k]
		fmt.Fprintf(&sb, "`%s` %s\n", t.Short, t.Name)
	}
	return strings.TrimRight(sb.String(), "\n")
}

func nameOf(avail []terms.Term, code source.TermCode) string {
	for _, t := range avail {
		if t.Code == code {
			return t.Name
		}
	}
	return source.FallbackTermName(code)
}

// termView is the reply to every successful /term: the term the user is on
// now (their pick or the default) and the terms they can switch to.
func termView(avail []terms.Term, active source.TermCode) view {
	return noticeView(colorNeutral, "Selected Term: "+nameOf(avail, active), termList(avail))
}
