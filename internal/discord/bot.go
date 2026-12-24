package discord

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/vhzhen/notifco/internal/source"
	"github.com/vhzhen/notifco/internal/store"
)

// CourseEnsurer fetches a course's sections on demand, so a user can watch a
// course nobody has subscribed to yet.
type CourseEnsurer interface {
	EnsureCourse(ctx context.Context, term source.TermCode, courseCode string) ([]source.SectionState, error)
}

// TermNamer resolves a term code to its display name ("1269" -> "Fall 2026").
// The UW API source implements it with a cache; implementations should fall
// back to a locally derived name rather than fail.
type TermNamer interface {
	TermName(ctx context.Context, term source.TermCode) (string, error)
}

// NoteProvider supplies per-section reserve notes, keyed by class number.
// Implemented by the schedule-page client. Optional: a nil provider just means
// /search shows no reserve lines.
type NoteProvider interface {
	Reserves(ctx context.Context, term source.TermCode, subject, catalog string) (map[int][]string, error)
}

const (
	// notesWaitSearch is how long /search waits for reserve notes. The command
	// is already deferred, so there is room, but the notes are a nice-to-have and
	// must not make /search feel slow.
	notesWaitSearch = 2500 * time.Millisecond
	// notesWaitPager is the wait on a Previous/Next click. Discord requires an
	// answer within 3 seconds and there is no deferral here, so this is short;
	// by then the first /search has normally already cached the notes.
	notesWaitPager = 700 * time.Millisecond
)

// UpstreamStatus reports whether the UW API is currently failing. Implemented
// by *source.Health.
type UpstreamStatus interface {
	Down() (since time.Time, down bool)
}

// sampleBanner heads every reply while the bot runs on the mock source, so
// sample data can never be mistaken for live seat counts.
const sampleBanner = "🧪 **Sample data, not live.** This bot is running on built-in test data. " +
	"Seat counts below are not real."

// Options configures the Bot.
type Options struct {
	// Health, when set, lets replies say when the UW API is not answering.
	Health UpstreamStatus
	// SampleData marks every reply as sample data (the mock source).
	SampleData bool
	// MaxCoursesPerUser caps how many distinct courses one user may watch.
	// Every watched course costs upstream requests from a budget everyone
	// shares, so one user must not be able to slow alerts for all. 0 = no cap.
	MaxCoursesPerUser int

	Token   string
	AppID   string
	GuildID string // empty = register commands globally
	Store   *store.Store
	Ensurer CourseEnsurer
	Namer   TermNamer
	// Notes supplies reserve notes. May be nil.
	Notes  NoteProvider
	Logger *slog.Logger
	// Terms supplies the published terms and the default. When nil, Term is
	// the only term and the default.
	Terms TermCatalog
	// Term is the fallback term when Terms is nil or has nothing yet.
	Term source.TermCode
}

// Bot wires discordgo to the store.
type Bot struct {
	opts    Options
	log     *slog.Logger
	session *discordgo.Session

	// appID is resolved once the session is open.
	appID string
}

// New creates a Bot. It does not connect; call Run.
func New(opts Options) (*Bot, error) {
	if opts.Token == "" {
		return nil, errors.New("discord: token is required")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	s, err := discordgo.New("Bot " + opts.Token)
	if err != nil {
		return nil, fmt.Errorf("discord: new session: %w", err)
	}
	// Only the guild intent is needed to receive interactions. No message
	// content intent, no member scraping: notifco reads nothing from chat.
	s.Identify.Intents = discordgo.IntentsGuilds

	return &Bot{opts: opts, log: opts.Logger, session: s}, nil
}

// Session exposes the underlying session, used by the delivery transport.
func (b *Bot) Session() *discordgo.Session { return b.session }

// termName resolves a term to its display name, never failing: a bare
// "1269" in the UI is worse than a locally derived "Fall 2026".
func (b *Bot) termName(ctx context.Context, term source.TermCode) string {
	if b.opts.Namer != nil {
		if n, err := b.opts.Namer.TermName(ctx, term); err == nil && strings.TrimSpace(n) != "" {
			return n
		}
	}
	return source.FallbackTermName(term)
}

// commands is the slash command set.
func commands() []*discordgo.ApplicationCommand {
	return []*discordgo.ApplicationCommand{
		{
			Name:        "search",
			Description: "Search UW courses and see live seat counts",
			Options: []*discordgo.ApplicationCommandOption{{
				Name:         "code",
				Description:  "Course code or title, e.g. CS 341",
				Type:         discordgo.ApplicationCommandOptionString,
				Required:     true,
				Autocomplete: true,
			}},
		},
		{
			Name:        "watch",
			Description: "Get a DM when a full section has a seat open up",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Name:         "code",
					Description:  "Course code, e.g. CS 341",
					Type:         discordgo.ApplicationCommandOptionString,
					Required:     true,
					Autocomplete: true,
				},
				{
					Name:         "section",
					Description:  "Section, e.g. LEC 001 (omit to watch all sections)",
					Type:         discordgo.ApplicationCommandOptionString,
					Required:     false,
					Autocomplete: true,
				},
			},
		},
		{
			Name:        "unwatch",
			Description: "Stop watching a section or a whole course",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Name:         "code",
					Description:  "Course code, e.g. CS 341",
					Type:         discordgo.ApplicationCommandOptionString,
					Required:     true,
					Autocomplete: true,
				},
				{
					Name:        "section",
					Description: "Section, e.g. LEC 001 (omit to unwatch the whole course)",
					Type:        discordgo.ApplicationCommandOptionString,
					Required:    false,
				},
			},
		},
		{
			Name:        "unwatchall",
			Description: "Stop watching every section of every course on your watchlist",
		},
		{
			Name:        "watchlist",
			Description: "Show the sections you are watching",
		},
		{
			Name:        "help",
			Description: "Show command examples and descriptions",
		},
		termCommand(),
	}
}

// Run connects, registers commands, and serves until ctx is cancelled.
func (b *Bot) Run(ctx context.Context) error {
	b.session.AddHandler(func(s *discordgo.Session, r *discordgo.Ready) {
		b.log.Info("discord connected", "user", r.User.Username, "guilds", len(r.Guilds))
	})
	b.session.AddHandler(b.handleInteraction)
	b.session.AddHandler(b.handleGuildCreate)

	if err := b.session.Open(); err != nil {
		return fmt.Errorf("discord: open: %w", err)
	}
	defer func() { _ = b.session.Close() }()

	appID := b.opts.AppID
	if appID == "" {
		appID = b.session.State.User.ID
	}
	b.appID = appID

	// Scope matters a lot here.
	//
	// Guild-scoped commands appear instantly but ONLY in that one guild, so a
	// bot invited elsewhere looks completely broken: the commands simply are
	// not there. That is a development convenience only.
	//
	// Global commands work in every server the bot is in, including ones it
	// joins later, which is what a publicly invitable bot needs. Changes to the
	// global set can take up to an hour to propagate, but a guild joining after
	// that is immediate.
	//
	// Do NOT also register guild-scoped copies: Discord lists a guild command
	// and a global command of the same name separately, so every command would
	// appear twice in the picker.
	if b.opts.GuildID != "" {
		registered, err := b.session.ApplicationCommandBulkOverwrite(appID, b.opts.GuildID, commands())
		if err != nil {
			return fmt.Errorf("discord: register guild commands: %w", err)
		}
		b.log.Warn("commands registered to a SINGLE guild only — "+
			"they will NOT appear in any other server. Unset DISCORD_GUILD_ID for a public bot.",
			"count", len(registered), "guild", b.opts.GuildID)
	} else {
		registered, err := b.session.ApplicationCommandBulkOverwrite(appID, "", commands())
		if err != nil {
			return fmt.Errorf("discord: register global commands: %w", err)
		}
		b.log.Info("slash commands registered globally", "count", len(registered))
	}

	<-ctx.Done()
	return nil
}

// handleGuildCreate logs guild joins. It deliberately does NOT register
// commands.
//
// An earlier version registered a guild-scoped copy of the command set here,
// intending to make commands available instantly instead of waiting for global
// propagation. That was wrong twice over:
//
//   - Discord does not merge a guild command with a global command of the same
//     name. It lists both, so every command appeared TWICE in the picker.
//   - It solved a problem that does not exist. The "up to an hour" delay applies
//     to propagating *changes* to the global command set. Once a global command
//     exists, a guild the bot joins later sees it immediately, because global
//     commands belong to the application rather than to any guild.
//
// Global registration alone is correct for a public bot.
func (b *Bot) handleGuildCreate(_ *discordgo.Session, g *discordgo.GuildCreate) {
	b.log.Info("joined guild", "guild", g.ID, "name", g.Name)
}

func (b *Bot) handleInteraction(s *discordgo.Session, i *discordgo.InteractionCreate) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	switch i.Type {
	case discordgo.InteractionApplicationCommand:
		b.handleCommand(ctx, s, i)
	case discordgo.InteractionApplicationCommandAutocomplete:
		b.handleAutocomplete(ctx, s, i)
	case discordgo.InteractionMessageComponent:
		b.handleComponent(ctx, s, i)
	}
}

// safely runs fn, converting a panic into an error. discordgo dispatches each
// interaction on its own goroutine, so an unrecovered panic would take the
// whole process down.
func (b *Bot) safely(what string, fn func() (view, error)) (v view, err error) {
	defer func() {
		if r := recover(); r != nil {
			b.log.Error("panic handling interaction", "what", what, "panic", r)
			err = errors.New("internal error")
		}
	}()
	return fn()
}

// errorView is the reply when a command fails. The error itself is logged, not
// shown: raw errors can carry internal details (hosts, SQL) that have no place
// in a public reply.
func errorView(err error) view {
	if errors.Is(err, source.ErrUnavailable) {
		return upstreamDownView()
	}
	return noticeView(colorFull, "Something went wrong",
		"That didn't work on my end. Try again in a moment.")
}

// upstreamDownView says plainly that UW's API is not answering.
func upstreamDownView() view {
	return noticeView(colorFull, "UW's course API isn't responding",
		"I couldn't get live seat counts from the University of Waterloo just now, "+
			"so I can't show this course. Try again in a few minutes.\n\n"+
			"Anything you're already watching is still being checked and alerts will go out once UW responds again.")
}

// upstreamWarning is a line explaining that the numbers in a reply may not be
// live. fetchFailed means this request's own fetch from UW failed; otherwise
// the warning appears only while the poller sees UW failing. lastObserved is
// when the shown counts were fetched.
func (b *Bot) upstreamWarning(fetchFailed bool, lastObserved time.Time) string {
	var since time.Time
	down := false
	if b.opts.Health != nil {
		since, down = b.opts.Health.Down()
	}
	if !fetchFailed && !down {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("⚠️ **UW's course API isn't responding")
	if down && !since.IsZero() {
		fmt.Fprintf(&sb, " (since <t:%d:R>)", since.Unix())
	}
	sb.WriteString(".** ")
	if !lastObserved.IsZero() {
		fmt.Fprintf(&sb, "These seat counts are from <t:%d:R> and may be out of date. ", lastObserved.Unix())
	} else {
		sb.WriteString("Seat counts may be out of date. ")
	}
	sb.WriteString("Alerts may be delayed until UW responds again.")
	return sb.String()
}

func newestObserved(sections []store.Section) time.Time {
	var t time.Time
	for _, s := range sections {
		if s.ObservedAt.After(t) {
			t = s.ObservedAt
		}
	}
	return t
}

func (b *Bot) handleCommand(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate) {
	data := i.ApplicationCommandData()

	// Defer immediately: Discord allows only 3 seconds to acknowledge, and a
	// cold course fetch can exceed that.
	if err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{Flags: discordgo.MessageFlagsEphemeral},
	}); err != nil {
		b.log.Error("defer failed", "command", data.Name, "err", err)
		return
	}

	v, err := b.safely(data.Name, func() (view, error) {
		switch data.Name {
		case "search":
			return b.cmdSearch(ctx, i, data)
		case "watch":
			return b.cmdWatch(ctx, i, data)
		case "unwatch":
			return b.cmdUnwatch(ctx, i, data)
		case "unwatchall":
			return b.cmdUnwatchAll(ctx, i)
		case "watchlist":
			return b.cmdWatchlist(ctx, i)
		case "help":
			return helpView(), nil
		case "term":
			return b.cmdTerm(ctx, i, data)
		default:
			return noticeView(colorWarn, "Unknown command", "I don't know that one."), nil
		}
	})
	if err != nil {
		b.log.Error("command failed", "command", data.Name, "err", err)
		v = errorView(err)
	}
	if b.opts.SampleData {
		v = withWarning(v, sampleBanner)
	}

	// Components must be sent as an explicit empty slice to clear them; a nil
	// pointer would leave the previous message's buttons in place.
	embeds := []*discordgo.MessageEmbed{v.embed}
	comps := v.components
	if comps == nil {
		comps = []discordgo.MessageComponent{}
	}
	if _, err := s.InteractionResponseEdit(i.Interaction, &discordgo.WebhookEdit{
		Embeds:     &embeds,
		Components: &comps,
	}); err != nil {
		b.log.Error("respond failed", "command", data.Name, "err", err)
	}
}

// handleComponent serves pager button clicks by re-rendering the requested page
// in place. The target page is carried in the button's custom ID, so no
// per-message state is stored anywhere.
func (b *Bot) handleComponent(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate) {
	id := i.MessageComponentData().CustomID
	kind, key, page, ok := parsePagerID(id)
	if !ok {
		// The disabled page indicator, or an ID from a future version. Just
		// acknowledge so Discord does not show "interaction failed".
		_ = s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
			Type: discordgo.InteractionResponseDeferredMessageUpdate,
		})
		return
	}

	v, err := b.safely("pager:"+kind, func() (view, error) {
		switch kind {
		case "s":
			// Keys are "term:course". A bare course is from a message sent
			// before terms were selectable: use the clicker's term.
			term, code, found := strings.Cut(key, ":")
			if !found {
				code, term = key, string(b.userTerm(ctx, interactionUserID(i)))
			}
			pv, err := b.searchPage(ctx, source.TermCode(term), code, page, notesWaitPager, false)
			if err == nil && pv.embed == nil {
				// The rows are gone (e.g. the term ended); never send an
				// empty embed, which Discord rejects.
				pv = noticeView(colorWarn, "Nothing to show",
					"This course has no sections stored any more. Run `/search` again.")
			}
			return pv, err
		case "w":
			return b.watchlistPage(ctx, interactionUserID(i), page)
		default:
			return view{}, fmt.Errorf("unknown pager %q", kind)
		}
	})
	if err != nil {
		b.log.Error("pager failed", "id", id, "err", err)
		v = errorView(err)
	}
	if b.opts.SampleData {
		v = withWarning(v, sampleBanner)
	}

	comps := v.components
	if comps == nil {
		comps = []discordgo.MessageComponent{}
	}
	if err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseUpdateMessage,
		Data: &discordgo.InteractionResponseData{
			Embeds:     []*discordgo.MessageEmbed{v.embed},
			Components: comps,
		},
	}); err != nil {
		b.log.Error("pager respond failed", "id", id, "err", err)
	}
}

func optString(opts []*discordgo.ApplicationCommandInteractionDataOption, name string) string {
	for _, o := range opts {
		if o.Name == name {
			return o.StringValue()
		}
	}
	return ""
}

// --- /search ----------------------------------------------------------------

func (b *Bot) cmdSearch(
	ctx context.Context, i *discordgo.InteractionCreate, data discordgo.ApplicationCommandInteractionData,
) (view, error) {
	query := optString(data.Options, "code")
	term := b.userTerm(ctx, interactionUserID(i))
	if strings.TrimSpace(query) == "" {
		return noticeView(colorWarn, "What should I search for?",
			"Give me a course code, e.g. `/search CS 341`."), nil
	}

	// If the query looks like a full course code, fetch it on demand so search
	// works even for a course nobody has watched yet, and so the counts shown
	// are live rather than whatever was stored last.
	var fetchErr error
	if _, _, err := source.SplitCourseCode(query); err == nil && b.opts.Ensurer != nil {
		if _, err := b.opts.Ensurer.EnsureCourse(ctx, term, query); err != nil {
			b.log.Warn("ensure course failed", "query", query, "err", err)
			fetchErr = err
		}
	}

	code := source.NormalizeCourseCode(query)
	if v, err := b.searchPage(ctx, term, code, 0, notesWaitSearch, fetchErr != nil); err != nil {
		return view{}, err
	} else if v.embed != nil {
		return v, nil
	}
	// Nothing stored and the live fetch failed: say UW is not answering,
	// rather than claim the course does not exist.
	if fetchErr != nil {
		if errors.Is(fetchErr, source.ErrUnavailable) {
			return upstreamDownView(), nil
		}
		return view{}, fetchErr
	}

	hits, err := b.opts.Store.SearchCourses(ctx, string(term), query, 10)
	if err != nil {
		return view{}, err
	}
	if len(hits) == 0 {
		return noticeView(colorWarn, "No course found",
			fmt.Sprintf("Nothing matched “%s” for %s.\n\nCheck the code, e.g. `/search MATH 135`, or switch terms with `/term`.",
				truncateRunes(query, 60), b.termName(ctx, term))), nil
	}
	return withWarning(matchesView(query, b.termName(ctx, term), hits),
		b.upstreamWarning(fetchErr != nil, time.Time{})), nil
}

// searchPage renders one page of a course's sections. It returns a zero view
// (nil embed) when the course has no sections, so callers can fall back to a
// text search. wait bounds how long to wait for reserve notes. fetchFailed
// says this request's live fetch from UW failed, so the stored counts shown
// are flagged as possibly out of date.
func (b *Bot) searchPage(ctx context.Context, term source.TermCode, code string, page int, wait time.Duration, fetchFailed bool) (view, error) {
	code = source.NormalizeCourseCode(code)
	sections, err := b.opts.Store.SectionsByCourse(ctx, string(term), code)
	if err != nil {
		return view{}, err
	}
	if len(sections) == 0 {
		return view{}, nil
	}
	warning := b.upstreamWarning(fetchFailed, newestObserved(sections))
	sections, notesUnavailable := b.attachReserves(ctx, term, code, sections, wait)
	v := searchViewWith(code, b.termName(ctx, term), sections, page,
		viewOptions{NotesUnavailable: notesUnavailable, Term: string(term)})
	return withWarning(v, warning), nil
}

// attachReserves fills in each section's Reserves from the notes provider.
//
// It can never make /search fail: any error, timeout or missing provider just
// leaves the sections as they were. The returned flag is true only when notes
// were wanted and could not be had, so the embed can say so instead of looking
// like the course has no reserves.
func (b *Bot) attachReserves(ctx context.Context, term source.TermCode, code string, sections []store.Section, wait time.Duration) ([]store.Section, bool) {
	if b.opts.Notes == nil {
		return sections, false
	}
	subject, catalog, err := source.SplitCourseCode(code)
	if err != nil {
		return sections, false
	}
	nctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()

	notes, err := b.opts.Notes.Reserves(nctx, term, subject, catalog)
	if err != nil {
		b.log.Debug("reserve notes unavailable", "course", code, "err", err)
		return sections, true
	}
	out := make([]store.Section, len(sections))
	copy(out, sections)
	for i := range out {
		out[i].Reserves = notes[out[i].ClassNumber]
	}
	return out, false
}

// --- /watch -----------------------------------------------------------------

func (b *Bot) cmdWatch(
	ctx context.Context, i *discordgo.InteractionCreate, data discordgo.ApplicationCommandInteractionData,
) (view, error) {
	code := optString(data.Options, "code")
	sectionInput := optString(data.Options, "section")

	if _, _, err := source.SplitCourseCode(code); err != nil {
		return noticeView(colorWarn, "That doesn't look like a course code",
			fmt.Sprintf("“%s” isn't a course code. Try `CS 341`.", truncateRunes(code, 60))), nil
	}

	term := b.userTerm(ctx, interactionUserID(i))

	// Fetch on demand so a brand-new course can be watched.
	var fetchErr error
	if b.opts.Ensurer != nil {
		if _, err := b.opts.Ensurer.EnsureCourse(ctx, term, code); err != nil {
			b.log.Warn("ensure course failed", "code", code, "err", err)
			fetchErr = err
		}
	}

	norm := source.NormalizeCourseCode(code)
	termName := b.termName(ctx, term)
	sections, err := b.opts.Store.SectionsByCourse(ctx, string(term), norm)
	if err != nil {
		return view{}, err
	}
	if len(sections) == 0 {
		// Unknown to us and UW did not answer: we cannot tell whether the
		// course exists, so say that instead of "no sections".
		if fetchErr != nil {
			if errors.Is(fetchErr, source.ErrUnavailable) {
				return upstreamDownView(), nil
			}
			return view{}, fetchErr
		}
		return noticeView(colorWarn, "No sections found",
			fmt.Sprintf("`%s` has no scheduled sections in %s. Switch terms with `/term`.", courseLabel(norm), termName)), nil
	}

	userID, err := b.opts.Store.UpsertUser(ctx, interactionUserID(i))
	if err != nil {
		return view{}, err
	}
	if limit := b.opts.MaxCoursesPerUser; limit > 0 {
		count, watchingThis, err := b.opts.Store.WatchedCourseCount(ctx, userID, string(term), norm)
		if err != nil {
			return view{}, err
		}
		if !watchingThis && count >= limit {
			return noticeView(colorWarn, "Watchlist full",
				fmt.Sprintf("You're watching %s, the most one person can. "+
					"Remove one with `/unwatch` (see `/watchlist`), then try again.",
					plural(count, "course"))), nil
		}
	}
	// Remember where to ping if DMs turn out to be closed.
	if i.GuildID != "" && i.ChannelID != "" {
		if err := b.opts.Store.SetFallbackChannel(ctx, userID, i.GuildID, i.ChannelID); err != nil {
			b.log.Warn("set fallback channel failed", "err", err)
		}
	}

	// No section given: watch all of them.
	targets := sections
	if strings.TrimSpace(sectionInput) != "" {
		sec, err := b.opts.Store.FindSection(ctx, string(term), norm, sectionInput)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return noticeView(colorWarn, "No such section",
					fmt.Sprintf("`%s` has no section “%s”.\n\n**Sections:** %s",
						courseLabel(norm), truncateRunes(sectionInput, 40), sectionNames(sections))), nil
			}
			return view{}, err
		}
		targets = []store.Section{*sec}
	}

	var added, already int
	for _, t := range targets {
		isNew, err := b.opts.Store.Subscribe(ctx, userID, t.ID)
		if err != nil {
			return view{}, err
		}
		if isNew {
			added++
		} else {
			already++
		}
	}
	// The watch itself is fine even while UW is down (the poller keeps trying),
	// but the counts in the confirmation may be stale, so say so.
	v := watchConfirmView(norm, sections[0].CourseTitle, termName, targets, added, already)
	return withWarning(v, b.upstreamWarning(fetchErr != nil, newestObserved(sections))), nil
}

func sectionNames(sections []store.Section) string {
	names := make([]string, 0, len(sections))
	for _, s := range sortSections(sections) {
		names = append(names, "`"+s.SectionName+"`")
	}
	return truncateRunes(strings.Join(names, ", "), 900)
}

// --- /unwatch ---------------------------------------------------------------

func (b *Bot) cmdUnwatch(
	ctx context.Context, i *discordgo.InteractionCreate, data discordgo.ApplicationCommandInteractionData,
) (view, error) {
	code := optString(data.Options, "code")
	sectionInput := optString(data.Options, "section")
	norm := source.NormalizeCourseCode(code)
	label := courseLabel(norm)

	userID, err := b.opts.Store.UpsertUser(ctx, interactionUserID(i))
	if err != nil {
		return view{}, err
	}
	term := b.userTerm(ctx, interactionUserID(i))
	termName := b.termName(ctx, term)

	if strings.TrimSpace(sectionInput) == "" {
		n, err := b.opts.Store.UnsubscribeCourse(ctx, userID, string(term), norm)
		if err != nil {
			return view{}, err
		}
		if n == 0 {
			return noticeView(colorWarn, "Nothing to remove",
				fmt.Sprintf("You weren't watching any section of `%s` in %s. "+
					"`/unwatch` acts on the term picked with `/term`.", label, termName)), nil
		}
		return noticeView(colorNeutral, "🛑 Stopped watching "+label,
			fmt.Sprintf("Removed **%s** of `%s`. Any alert not yet sent has been cancelled.",
				plural(int(n), "section"), label)), nil
	}

	sec, err := b.opts.Store.FindSection(ctx, string(term), norm, sectionInput)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return noticeView(colorWarn, "No such section",
				fmt.Sprintf("`%s` has no section “%s” in %s.", label, truncateRunes(sectionInput, 40), termName)), nil
		}
		return view{}, err
	}
	ok, err := b.opts.Store.Unsubscribe(ctx, userID, sec.ID)
	if err != nil {
		return view{}, err
	}
	if !ok {
		return noticeView(colorWarn, "Nothing to remove",
			fmt.Sprintf("You weren't watching `%s` `%s` in %s.", label, sec.SectionName, termName)), nil
	}
	return noticeView(colorNeutral, "🛑 Stopped watching "+label,
		fmt.Sprintf("Removed `%s`. Any alert not yet sent has been cancelled.", sec.SectionName)), nil
}

// --- /unwatchall ------------------------------------------------------------

// cmdUnwatchAll clears the caller's whole watchlist: every section of every
// course, in every term.
func (b *Bot) cmdUnwatchAll(ctx context.Context, i *discordgo.InteractionCreate) (view, error) {
	userID, err := b.opts.Store.UpsertUser(ctx, interactionUserID(i))
	if err != nil {
		return view{}, err
	}
	sections, courses, err := b.opts.Store.UnsubscribeAll(ctx, userID)
	if err != nil {
		return view{}, err
	}
	return unwatchAllView(sections, courses), nil
}

// --- /watchlist -------------------------------------------------------------

func (b *Bot) cmdWatchlist(ctx context.Context, i *discordgo.InteractionCreate) (view, error) {
	return b.watchlistPage(ctx, interactionUserID(i), 0)
}

func (b *Bot) watchlistPage(ctx context.Context, discordUserID string, page int) (view, error) {
	userID, err := b.opts.Store.UpsertUser(ctx, discordUserID)
	if err != nil {
		return view{}, err
	}
	items, err := b.opts.Store.Watchlist(ctx, userID)
	if err != nil {
		return view{}, err
	}

	// Resolve each distinct term once. Normally that is a single term, but a
	// watch made before a term rollover can linger.
	names := make(map[string]string)
	for _, it := range items {
		t := it.Section.TermCode
		if _, done := names[t]; !done {
			names[t] = b.termName(ctx, source.TermCode(t))
		}
	}
	v := watchlistView(items, names, page)
	if len(items) > 0 {
		secs := make([]store.Section, len(items))
		for k, it := range items {
			secs[k] = it.Section
		}
		v = withWarning(v, b.upstreamWarning(false, newestObserved(secs)))
	}
	return v, nil
}

// --- autocomplete -----------------------------------------------------------

// handleAutocomplete suggests course codes (with titles) and section names.
func (b *Bot) handleAutocomplete(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate) {
	data := i.ApplicationCommandData()
	var choices []*discordgo.ApplicationCommandOptionChoice

	var focused, codeVal string
	for _, o := range data.Options {
		if o.Focused {
			focused = o.Name
		}
		if o.Name == "code" {
			codeVal = o.StringValue()
		}
	}

	switch {
	case data.Name == "term":
		choices = termChoices(b.availableTerms(ctx), optString(data.Options, "term"))
	case focused == "code":
		term := b.userTerm(ctx, interactionUserID(i))
		if hits, err := b.opts.Store.SearchCourses(ctx, string(term), codeVal, 25); err == nil {
			for _, h := range hits {
				label := courseLabel(h.CourseCode)
				if h.CourseTitle != "" {
					label += " - " + h.CourseTitle
				}
				choices = append(choices, &discordgo.ApplicationCommandOptionChoice{
					// The shown name carries the title; the submitted value
					// stays the bare code so the handlers keep working.
					Name:  truncateRunes(label, maxChoiceName),
					Value: strings.ToUpper(h.CourseCode),
				})
			}
		}
	case focused == "section":
		term := b.userTerm(ctx, interactionUserID(i))
		norm := source.NormalizeCourseCode(codeVal)
		if sections, err := b.opts.Store.SectionsByCourse(ctx, string(term), norm); err == nil {
			for _, sec := range sortSections(sections) {
				choices = append(choices, &discordgo.ApplicationCommandOptionChoice{
					Name:  truncateRunes(fmt.Sprintf("%s (%d/%d)", sec.SectionName, sec.Enrolled, sec.Capacity), maxChoiceName),
					Value: sec.SectionName,
				})
				if len(choices) >= 25 {
					break
				}
			}
		}
	}

	if err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionApplicationCommandAutocompleteResult,
		Data: &discordgo.InteractionResponseData{Choices: choices},
	}); err != nil {
		b.log.Debug("autocomplete respond failed", "err", err)
	}
}

func interactionUserID(i *discordgo.InteractionCreate) string {
	if i.Member != nil && i.Member.User != nil {
		return i.Member.User.ID
	}
	if i.User != nil {
		return i.User.ID
	}
	return ""
}
