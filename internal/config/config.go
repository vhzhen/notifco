// Package config loads notifco's configuration from the environment.
//
// There is no config file. Everything comes from env vars so the same binary
// runs unchanged in docker-compose, on a VM under systemd, and in CI.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/vhzhen/notifco/internal/source"
)

// Config is the fully resolved runtime configuration.
type Config struct {
	// Discord
	DiscordToken string
	DiscordAppID string
	// GuildID, when set, registers slash commands to a single guild instead of
	// globally. Guild commands appear instantly; global ones take up to an hour
	// to propagate, which makes development painful.
	DiscordGuildID string

	// Upstream data source
	Source    string // "uwapi" | "mock"
	UWAPIKey  string
	UWAPIBase string

	// Storage
	DatabaseURL string
	RedisURL    string
	// DBMaxConns caps the Postgres pool. Lower it on small hosts: each backend
	// costs Postgres memory, and a 1 GB VM cannot afford many.
	DBMaxConns int

	// ScheduleNotes enables reserve notes ("Reserve: Year 1 students") in
	// /search. They are NOT in the Open Data API, so this reads UW's public
	// Schedule of Classes web page: a second upstream with no published terms.
	// It is on by default but is the one thing here to switch off first if UW
	// objects. Ignored (always off) with the mock source, so CI and local runs
	// never touch the site.
	ScheduleNotes bool

	// DefaultTerm, when set, pins the term users get before they pick one with
	// /term (e.g. "1271" or "W27"). Empty means the newest published term.
	// Ignored, with a warning, while that term is not published.
	DefaultTerm string

	// Poller
	PollInterval time.Duration
	HotInterval  time.Duration
	HotMax       int
	PollWorkers  int
	RateLimit    int // upstream requests per minute
	MaxInterval  time.Duration

	// MaxCoursesPerUser caps distinct courses one user may watch. Each watched
	// course costs upstream requests from a shared budget. 0 disables the cap.
	MaxCoursesPerUser int

	// Notifier
	NotifyWorkers int
	Cooldown      time.Duration
	MaxAttempts   int

	// Ops
	MetricsAddr string
	LogLevel    string
}

// SourceMock reports whether the mock upstream is in use.
func (c *Config) SourceMock() bool { return c.Source == "mock" }

// UseScheduleNotes reports whether the schedule page should actually be read:
// enabled in config AND not running on the mock source.
func (c *Config) UseScheduleNotes() bool { return c.ScheduleNotes && !c.SourceMock() }

// Load reads configuration from the environment and validates it for the given
// role ("bot", "poller", or "all"). Validation is role-aware because the poller
// does not need a Discord token and the bot does not need an API key.
func Load(role string) (*Config, error) {
	c := &Config{
		DiscordToken:   os.Getenv("DISCORD_TOKEN"),
		DiscordAppID:   os.Getenv("DISCORD_APP_ID"),
		DiscordGuildID: os.Getenv("DISCORD_GUILD_ID"),

		Source:    strings.ToLower(envDefault("NOTIFCO_SOURCE", "")),
		UWAPIKey:  os.Getenv("UW_API_KEY"),
		UWAPIBase: envDefault("UW_API_BASE", "https://openapi.data.uwaterloo.ca/v3"),

		DatabaseURL: envDefault("DATABASE_URL",
			"postgres://notifco:notifco@localhost:5432/notifco?sslmode=disable"),
		RedisURL: envDefault("REDIS_URL", "redis://localhost:6379/0"),

		MetricsAddr: envDefault("METRICS_ADDR", ":9090"),
		LogLevel:    envDefault("LOG_LEVEL", "info"),
	}

	var err error
	if c.PollInterval, err = envDuration("NOTIFCO_POLL_INTERVAL", 60*time.Second); err != nil {
		return nil, err
	}
	if c.HotInterval, err = envDuration("NOTIFCO_HOT_INTERVAL", 15*time.Second); err != nil {
		return nil, err
	}
	// MaxInterval caps how far a quiet watched course's polling widens. Kept
	// short: a seat that fills and frees again between two polls is never seen,
	// so a long ceiling silently breaks the "under a minute" promise.
	if c.MaxInterval, err = envDuration("NOTIFCO_MAX_INTERVAL", 4*time.Minute); err != nil {
		return nil, err
	}
	if c.Cooldown, err = envDuration("NOTIFCO_COOLDOWN", 30*time.Minute); err != nil {
		return nil, err
	}
	if c.HotMax, err = envInt("NOTIFCO_HOT_MAX", 50); err != nil {
		return nil, err
	}
	if c.PollWorkers, err = envInt("NOTIFCO_POLL_WORKERS", 4); err != nil {
		return nil, err
	}
	// Default to the documented 120 req/min. Measured headroom is ~409 req/min
	// (see VERIFIED.md), but the UW docs call the limit experimental and send no
	// rate-limit headers, so the extra is treated as safety margin, not budget.
	if c.RateLimit, err = envInt("NOTIFCO_RATE_LIMIT", 120); err != nil {
		return nil, err
	}
	if c.NotifyWorkers, err = envInt("NOTIFCO_NOTIFY_WORKERS", 8); err != nil {
		return nil, err
	}
	if c.MaxAttempts, err = envInt("NOTIFCO_MAX_ATTEMPTS", 6); err != nil {
		return nil, err
	}
	if c.MaxCoursesPerUser, err = envInt("NOTIFCO_MAX_COURSES_PER_USER", 25); err != nil {
		return nil, err
	}
	if c.DBMaxConns, err = envInt("NOTIFCO_DB_MAX_CONNS", 16); err != nil {
		return nil, err
	}
	if c.ScheduleNotes, err = envBool("NOTIFCO_SCHEDULE_NOTES", true); err != nil {
		return nil, err
	}
	if v := strings.TrimSpace(os.Getenv("NOTIFCO_DEFAULT_TERM")); v != "" {
		t, ok := source.ParseTerm(v)
		if !ok {
			return nil, fmt.Errorf("NOTIFCO_DEFAULT_TERM: %q is not a term (try 1271 or W27)", v)
		}
		c.DefaultTerm = string(t)
	}

	// Choosing the source. Live data is the default and the only thing a real
	// deployment should ever serve. The mock serves canned sample data that
	// looks real, so it must be asked for by name: a missing key is an error,
	// never a silent switch to fake seat counts.
	if c.Source == "" {
		c.Source = "uwapi"
	}
	if c.Source != "uwapi" && c.Source != "mock" {
		return nil, fmt.Errorf("NOTIFCO_SOURCE must be \"uwapi\" or \"mock\", got %q", c.Source)
	}
	if c.Source == "uwapi" && c.UWAPIKey == "" {
		return nil, errors.New("UW_API_KEY is required: notifco serves live UW data. " +
			"Register a key (see .env.sample), or set NOTIFCO_SOURCE=mock to run on " +
			"built-in sample data for local development")
	}

	if err := c.validate(role); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Config) validate(role string) error {
	switch role {
	case "bot", "all":
		if c.DiscordToken == "" {
			return errors.New("DISCORD_TOKEN is required to run the bot")
		}
		if c.DiscordAppID == "" {
			return errors.New("DISCORD_APP_ID is required to register slash commands")
		}
		// Sample data must never reach the public. Globally registered commands
		// work in every server the bot is in, so the mock is only allowed with
		// commands scoped to one development server.
		if c.SourceMock() && c.DiscordGuildID == "" {
			return errors.New("NOTIFCO_SOURCE=mock serves sample data, not live seat counts, " +
				"so it requires DISCORD_GUILD_ID (commands registered to your test server only)")
		}
	case "poller":
		// The poller never talks to Discord.
	default:
		return fmt.Errorf("unknown role %q (want bot, poller, or all)", role)
	}

	if c.PollInterval <= 0 {
		return errors.New("NOTIFCO_POLL_INTERVAL must be positive")
	}
	if c.HotInterval <= 0 {
		return errors.New("NOTIFCO_HOT_INTERVAL must be positive")
	}
	if c.HotInterval > c.PollInterval {
		return fmt.Errorf("NOTIFCO_HOT_INTERVAL (%s) must not exceed NOTIFCO_POLL_INTERVAL (%s)",
			c.HotInterval, c.PollInterval)
	}
	if c.MaxInterval < c.PollInterval {
		return fmt.Errorf("NOTIFCO_MAX_INTERVAL (%s) must not be less than NOTIFCO_POLL_INTERVAL (%s)",
			c.MaxInterval, c.PollInterval)
	}
	if c.RateLimit <= 0 {
		return errors.New("NOTIFCO_RATE_LIMIT must be positive")
	}
	if c.PollWorkers <= 0 || c.NotifyWorkers <= 0 {
		return errors.New("worker counts must be positive")
	}
	if c.MaxAttempts <= 0 {
		return errors.New("NOTIFCO_MAX_ATTEMPTS must be positive")
	}
	if c.MaxCoursesPerUser < 0 {
		return errors.New("NOTIFCO_MAX_COURSES_PER_USER must be 0 (no limit) or positive")
	}
	return nil
}

// Redacted returns a loggable summary with no secrets in it.
func (c *Config) Redacted() string {
	return fmt.Sprintf(
		"source=%s key=%s poll=%s hot=%s workers=%d/%d rate=%d/min cooldown=%s attempts=%d schedule_notes=%v default_term=%s",
		c.Source, present(c.UWAPIKey), c.PollInterval, c.HotInterval,
		c.PollWorkers, c.NotifyWorkers, c.RateLimit, c.Cooldown, c.MaxAttempts, c.UseScheduleNotes(), defaultTermLabel(c.DefaultTerm),
	)
}

func defaultTermLabel(t string) string {
	if t == "" {
		return "newest"
	}
	return t
}

func present(s string) string {
	if s == "" {
		return "absent"
	}
	return "set"
}

func envDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) (int, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %q is not an integer", key, v)
	}
	return n, nil
}

func envBool(key string, def bool) (bool, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def, nil
	}
	switch strings.ToLower(v) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	}
	return false, fmt.Errorf("%s: %q is not a boolean (use true or false)", key, v)
}

func envDuration(key string, def time.Duration) (time.Duration, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %q is not a duration (try 60s, 5m)", key, v)
	}
	return d, nil
}
