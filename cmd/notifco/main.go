// Command notifco is a Discord bot that DMs University of Waterloo students
// when a watched course section goes from full to having an open seat.
//
// Roles:
//
//	notifco bot      slash commands and message delivery
//	notifco poller   upstream polling, transition detection, fan-out
//	notifco all      both in one process (what the free-tier deploy uses)
//	notifco poll     one-shot poll of every watched course, then exit
//	notifco migrate  apply database migrations and exit
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/vhzhen/notifco/internal/config"
	"github.com/vhzhen/notifco/internal/differ"
	"github.com/vhzhen/notifco/internal/discord"
	"github.com/vhzhen/notifco/internal/metrics"
	"github.com/vhzhen/notifco/internal/notifier"
	"github.com/vhzhen/notifco/internal/poller"
	"github.com/vhzhen/notifco/internal/source"
	"github.com/vhzhen/notifco/internal/source/mock"
	"github.com/vhzhen/notifco/internal/source/schedpage"
	"github.com/vhzhen/notifco/internal/source/uwapi"
	"github.com/vhzhen/notifco/internal/store"
	"github.com/vhzhen/notifco/internal/terms"
)

// termRefreshInterval is how often the bot re-checks which terms UW has
// published. A new term appears a few times a year without notice; checking
// every few hours costs a handful of small requests.
const termRefreshInterval = 6 * time.Hour

func main() {
	role := "all"
	if len(os.Args) > 1 {
		role = os.Args[1]
	}
	switch role {
	case "-h", "--help", "help":
		usage()
		return
	}

	if err := run(role); err != nil {
		fmt.Fprintf(os.Stderr, "notifco: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Print(`notifco — DMs you when a full UW course section opens up

Usage:
  notifco [role]

Roles:
  all       bot + poller in one process (default)
  bot       slash commands and delivery only
  poller    polling and detection only
  poll      one-shot poll of watched courses, then exit
  migrate   apply database migrations, then exit

Configuration is entirely via environment variables; see .env.sample.
`)
}

func run(role string) error {
	// migrate and poll do not need Discord credentials.
	cfgRole := role
	switch role {
	case "migrate", "poll":
		cfgRole = "poller"
	}

	cfg, err := config.Load(cfgRole)
	if err != nil {
		return err
	}

	log := newLogger(cfg.LogLevel)
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(),
		os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, cfg.DatabaseURL, cfg.DBMaxConns)
	if err != nil {
		return err
	}
	defer st.Close()

	if err := st.Migrate(ctx); err != nil {
		return err
	}
	if role == "migrate" {
		log.Info("migrations applied")
		return nil
	}
	log.Info("database ready")

	rdb, err := openRedis(ctx, cfg.RedisURL)
	if err != nil {
		return err
	}
	defer func() { _ = rdb.Close() }()
	log.Info("redis ready")

	m := metrics.New()

	rawSrc, err := buildSource(cfg, log, m)
	if err != nil {
		return err
	}
	// Every data call is recorded, so replies can say when UW is not answering.
	health := &source.Health{}
	var src source.CourseSource = source.NewMonitored(rawSrc, health)

	// A UW outage at boot must not keep the bot offline: users would only see
	// "the application did not respond". Start on the term implied by today's
	// date and let every reply say the API is down until it recovers.
	term, err := src.CurrentTerm(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		term = source.TermForDate(time.Now())
		log.Error("UW API not responding at startup; starting anyway on the term for today's date",
			"term", term, "err", err)
	}
	log.Info("notifco starting",
		"role", role, "term", term, "config", cfg.Redacted())

	d := differ.New(rdb)

	// The transport is only wired when Discord is in play. The poller alone
	// still enqueues; the rows simply wait for a bot process to drain them.
	var transport notifier.Transport = noopTransport{log: log}
	var bot *discord.Bot
	var termRes *terms.Resolver

	notif := notifier.New(notifier.Options{
		Store:       st,
		Transport:   transport,
		Metrics:     m,
		Logger:      log,
		Workers:     cfg.NotifyWorkers,
		MaxAttempts: cfg.MaxAttempts,
		Cooldown:    cfg.Cooldown,
	})

	pol := poller.New(poller.Options{
		Source:       src,
		Store:        st,
		Differ:       d,
		Enqueuer:     notif,
		Metrics:      m,
		Logger:       log,
		BaseInterval: cfg.PollInterval,
		HotInterval:  cfg.HotInterval,
		MaxInterval:  cfg.MaxInterval,
		HotMax:       cfg.HotMax,
		Workers:      cfg.PollWorkers,
	})

	if role == "poll" {
		if err := pol.RunOnce(ctx); err != nil {
			return err
		}
		n, err := notif.DrainOnce(ctx)
		if err != nil {
			return err
		}
		log.Info("one-shot poll complete", "delivered", n)
		return nil
	}

	if role == "bot" || role == "all" {
		// Reserve notes come from UW's public schedule page, a second upstream
		// beyond the Open Data API. Built only when enabled, and never with the
		// mock source. The interface value must stay a true nil when off:
		// assigning a nil *Client would make `Notes != nil` pass in the bot.
		var notes discord.NoteProvider
		if cfg.UseScheduleNotes() {
			notes = schedpage.New(schedpage.Options{Logger: log})
			log.Info("reserve notes enabled (reads UW's public schedule page, on demand, cached)")
		} else {
			log.Info("reserve notes disabled")
		}
		// Published terms for /term. Resolved before the bot starts so the
		// very first /search already lands on the right default.
		termRes = terms.New(src, terms.Options{
			Pinned: source.TermCode(cfg.DefaultTerm),
			Logger: log,
		})
		// On failure the resolver stays empty, the bot falls back to `term`,
		// and termRes.Run keeps retrying every minute.
		if _, err := termRes.Refresh(ctx); err != nil {
			log.Error("could not resolve published terms; will retry", "err", err)
		}
		bot, err = discord.New(discord.Options{
			Token:      cfg.DiscordToken,
			AppID:      cfg.DiscordAppID,
			GuildID:    cfg.DiscordGuildID,
			Store:      st,
			Ensurer:    pol,
			Namer:      src,
			Notes:      notes,
			Logger:     log,
			Term:       term,
			Terms:      termRes,
			Health:     health,
			SampleData: cfg.SourceMock(),

			MaxCoursesPerUser: cfg.MaxCoursesPerUser,
		})
		if err != nil {
			return err
		}
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 4)

	// Metrics and health endpoint.
	srv := &http.Server{
		Addr:              cfg.MetricsAddr,
		Handler:           m.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		log.Info("metrics listening", "addr", cfg.MetricsAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("metrics server: %w", err)
		}
	}()

	if bot != nil {
		// Connect first so the session is live, then point the notifier at it.
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := bot.Run(ctx); err != nil {
				errCh <- err
			}
		}()
		// Give the gateway a moment to establish before delivering.
		time.Sleep(2 * time.Second)
		notif.SetTransport(discord.NewTransport(bot.Session(), st, src, log))

		// Seed every published term's catalog so /search works immediately,
		// then keep checking for newly published terms and seed those too.
		seed := func(ctx context.Context, t source.TermCode) {
			if err := pol.SeedCatalog(ctx, t); err != nil {
				log.Warn("catalog seed failed", "term", t, "err", err)
			}
		}
		go func() {
			for _, t := range termRes.Available() {
				seed(ctx, t.Code)
			}
			termRes.Run(ctx, termRefreshInterval, seed)
		}()
	}

	// Only drain the outbox when there is a real transport. In poller-only mode
	// rows stay 'pending' for a bot process to deliver, rather than burning
	// retry attempts against a transport that cannot work.
	if bot != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := notif.Run(ctx); err != nil {
				errCh <- err
			}
		}()
	} else {
		log.Info("poller-only mode: notifications will queue for a bot process to deliver")
	}

	if role == "poller" || role == "all" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := pol.Run(ctx); err != nil {
				errCh <- err
			}
		}()
	}

	// Wait for a signal or a fatal error.
	var runErr error
	select {
	case <-ctx.Done():
		log.Info("shutdown signal received")
	case runErr = <-errCh:
		log.Error("fatal error", "err", runErr)
		stop()
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	wg.Wait()
	log.Info("notifco stopped")
	return runErr
}

func buildSource(cfg *config.Config, log *slog.Logger, m *metrics.Metrics) (source.CourseSource, error) {
	if cfg.SourceMock() {
		log.Warn("using MOCK course source (NOTIFCO_SOURCE=mock): sample data, NOT live seat counts; " +
			"every reply is labelled as sample data")
		return mock.New()
	}
	return uwapi.New(uwapi.Options{
		BaseURL:           cfg.UWAPIBase,
		APIKey:            cfg.UWAPIKey,
		RequestsPerMinute: cfg.RateLimit,
		Logger:            log,
		Observer:          m,
	})
}

func openRedis(ctx context.Context, url string) (*redis.Client, error) {
	opt, err := redis.ParseURL(url)
	if err != nil {
		return nil, fmt.Errorf("parse REDIS_URL: %w", err)
	}
	c := redis.NewClient(opt)
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := c.Ping(pingCtx).Err(); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("redis ping: %w", err)
	}
	return c, nil
}

func newLogger(level string) *slog.Logger {
	var lv slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lv = slog.LevelDebug
	case "warn":
		lv = slog.LevelWarn
	case "error":
		lv = slog.LevelError
	default:
		lv = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: lv}))
}

// noopTransport stands in when no Discord session exists (poller-only mode).
// Rows stay pending so a bot process can deliver them later.
type noopTransport struct{ log *slog.Logger }

func (n noopTransport) Deliver(_ context.Context, d store.Delivery) (string, error) {
	return "", fmt.Errorf("no Discord transport in this process (notification %d queued)", d.ID)
}
