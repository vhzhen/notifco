package config

import (
	"strings"
	"testing"
	"time"
)

// TestLoadNeverFallsBackToMock: a missing key must be a startup error, never a
// silent switch to sample data that looks like live seat counts.
func TestLoadNeverFallsBackToMock(t *testing.T) {
	t.Setenv("UW_API_KEY", "")
	t.Setenv("NOTIFCO_SOURCE", "")

	_, err := Load("poller")
	if err == nil {
		t.Fatal("Load with no UW_API_KEY should fail, not fall back to sample data")
	}
	if !strings.Contains(err.Error(), "UW_API_KEY") {
		t.Errorf("error should name UW_API_KEY, got %v", err)
	}
}

// TestMockBotNeedsGuild: the mock may only serve one development server, so
// sample data can never be registered as global commands.
func TestMockBotNeedsGuild(t *testing.T) {
	t.Setenv("NOTIFCO_SOURCE", "mock")
	t.Setenv("DISCORD_TOKEN", "tok")
	t.Setenv("DISCORD_APP_ID", "app")
	t.Setenv("DISCORD_GUILD_ID", "")
	if _, err := Load("all"); err == nil {
		t.Fatal("mock source with global commands should be rejected")
	}
	t.Setenv("DISCORD_GUILD_ID", "123")
	if _, err := Load("all"); err != nil {
		t.Fatalf("mock source scoped to one guild should load: %v", err)
	}
}

func TestLoadInfersUwapiWithKey(t *testing.T) {
	t.Setenv("UW_API_KEY", "dummy-key")
	t.Setenv("NOTIFCO_SOURCE", "")

	c, err := Load("poller")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Source != "uwapi" {
		t.Errorf("Source = %q, want uwapi when a key is present", c.Source)
	}
}

func TestLoadRejectsUwapiWithoutKey(t *testing.T) {
	t.Setenv("UW_API_KEY", "")
	t.Setenv("NOTIFCO_SOURCE", "uwapi")

	if _, err := Load("poller"); err == nil {
		t.Fatal("expected an error when NOTIFCO_SOURCE=uwapi but no key is set")
	}
}

func TestLoadRejectsUnknownSource(t *testing.T) {
	t.Setenv("NOTIFCO_SOURCE", "wat")
	if _, err := Load("poller"); err == nil {
		t.Fatal("expected an error for an unknown source")
	}
}

func TestBotRoleRequiresDiscordCredentials(t *testing.T) {
	t.Setenv("NOTIFCO_SOURCE", "mock")
	t.Setenv("DISCORD_GUILD_ID", "123")
	t.Setenv("DISCORD_TOKEN", "")
	t.Setenv("DISCORD_APP_ID", "")

	if _, err := Load("bot"); err == nil {
		t.Fatal("bot role must require DISCORD_TOKEN")
	}

	t.Setenv("DISCORD_TOKEN", "tok")
	if _, err := Load("bot"); err == nil {
		t.Fatal("bot role must require DISCORD_APP_ID")
	}

	t.Setenv("DISCORD_APP_ID", "app")
	if _, err := Load("bot"); err != nil {
		t.Fatalf("bot role with both credentials should load: %v", err)
	}
}

func TestPollerRoleDoesNotRequireDiscord(t *testing.T) {
	t.Setenv("NOTIFCO_SOURCE", "mock")
	t.Setenv("DISCORD_TOKEN", "")
	t.Setenv("DISCORD_APP_ID", "")

	if _, err := Load("poller"); err != nil {
		t.Fatalf("poller role should not need Discord credentials: %v", err)
	}
}

func TestUnknownRoleRejected(t *testing.T) {
	t.Setenv("NOTIFCO_SOURCE", "mock")
	if _, err := Load("frobnicate"); err == nil {
		t.Fatal("expected an error for an unknown role")
	}
}

func TestDurationAndIntParsing(t *testing.T) {
	t.Setenv("NOTIFCO_SOURCE", "mock")
	t.Setenv("NOTIFCO_POLL_INTERVAL", "90s")
	t.Setenv("NOTIFCO_HOT_INTERVAL", "10s")
	t.Setenv("NOTIFCO_RATE_LIMIT", "200")

	c, err := Load("poller")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.PollInterval != 90*time.Second {
		t.Errorf("PollInterval = %s, want 90s", c.PollInterval)
	}
	if c.HotInterval != 10*time.Second {
		t.Errorf("HotInterval = %s, want 10s", c.HotInterval)
	}
	if c.RateLimit != 200 {
		t.Errorf("RateLimit = %d, want 200", c.RateLimit)
	}
}

func TestBadDurationRejected(t *testing.T) {
	t.Setenv("NOTIFCO_SOURCE", "mock")
	t.Setenv("NOTIFCO_POLL_INTERVAL", "ninety")
	if _, err := Load("poller"); err == nil {
		t.Fatal("expected an error for an unparseable duration")
	}
}

func TestHotIntervalMustNotExceedBase(t *testing.T) {
	t.Setenv("NOTIFCO_SOURCE", "mock")
	t.Setenv("NOTIFCO_POLL_INTERVAL", "30s")
	t.Setenv("NOTIFCO_HOT_INTERVAL", "60s")
	if _, err := Load("poller"); err == nil {
		t.Fatal("hot interval larger than base interval should be rejected")
	}
}

func TestRedactedHidesKey(t *testing.T) {
	t.Setenv("UW_API_KEY", "super-secret-value")
	t.Setenv("NOTIFCO_SOURCE", "uwapi")

	c, err := Load("poller")
	if err != nil {
		t.Fatal(err)
	}
	out := c.Redacted()
	if strings.Contains(out, "super-secret-value") {
		t.Fatalf("Redacted() leaked the API key: %q", out)
	}
	if !strings.Contains(out, "key=set") {
		t.Errorf("Redacted() should report key presence, got %q", out)
	}
}

func TestScheduleNotesDefaultsOn(t *testing.T) {
	t.Setenv("UW_API_KEY", "dummy-key")
	t.Setenv("NOTIFCO_SOURCE", "uwapi")
	t.Setenv("NOTIFCO_SCHEDULE_NOTES", "")
	cfg, err := Load("poller")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ScheduleNotes || !cfg.UseScheduleNotes() {
		t.Error("schedule notes should default to on with a real source")
	}
}

func TestScheduleNotesKillSwitch(t *testing.T) {
	t.Setenv("UW_API_KEY", "dummy-key")
	t.Setenv("NOTIFCO_SOURCE", "uwapi")
	for _, off := range []string{"false", "0", "no", "off", "FALSE", " Off "} {
		t.Setenv("NOTIFCO_SCHEDULE_NOTES", off)
		cfg, err := Load("poller")
		if err != nil {
			t.Fatalf("%q: %v", off, err)
		}
		if cfg.UseScheduleNotes() {
			t.Errorf("NOTIFCO_SCHEDULE_NOTES=%q did not switch it off", off)
		}
	}
	for _, on := range []string{"true", "1", "yes", "ON"} {
		t.Setenv("NOTIFCO_SCHEDULE_NOTES", on)
		cfg, err := Load("poller")
		if err != nil || !cfg.UseScheduleNotes() {
			t.Errorf("%q: (%v, %v), want on", on, cfg != nil && cfg.UseScheduleNotes(), err)
		}
	}
}

// TestScheduleNotesNeverOnWithTheMock: CI and local development must never
// reach out to UW's website, whatever the flag says.
func TestScheduleNotesNeverOnWithTheMock(t *testing.T) {
	t.Setenv("UW_API_KEY", "")
	t.Setenv("NOTIFCO_SOURCE", "mock")
	t.Setenv("NOTIFCO_SCHEDULE_NOTES", "true")
	cfg, err := Load("poller")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ScheduleNotes {
		t.Fatal("the flag itself should still read true")
	}
	if cfg.UseScheduleNotes() {
		t.Error("the mock source must disable schedule notes regardless of the flag")
	}
}

func TestScheduleNotesRejectsGarbage(t *testing.T) {
	t.Setenv("NOTIFCO_SOURCE", "mock")
	t.Setenv("NOTIFCO_SCHEDULE_NOTES", "maybe")
	if _, err := Load("poller"); err == nil {
		t.Fatal("a non-boolean value should be an error, not silently treated as on or off")
	}
}

func TestDefaultTerm(t *testing.T) {
	t.Setenv("UW_API_KEY", "")
	t.Setenv("NOTIFCO_SOURCE", "mock")

	t.Setenv("NOTIFCO_DEFAULT_TERM", "")
	c, err := Load("poller")
	if err != nil {
		t.Fatal(err)
	}
	if c.DefaultTerm != "" {
		t.Errorf("unset DefaultTerm = %q, want empty (newest published)", c.DefaultTerm)
	}

	for _, v := range []string{"W27", "1271", "Winter 2027"} {
		t.Setenv("NOTIFCO_DEFAULT_TERM", v)
		c, err := Load("poller")
		if err != nil {
			t.Fatalf("%q: %v", v, err)
		}
		if c.DefaultTerm != "1271" {
			t.Errorf("%q: DefaultTerm = %q, want 1271", v, c.DefaultTerm)
		}
	}

	t.Setenv("NOTIFCO_DEFAULT_TERM", "next")
	if _, err := Load("poller"); err == nil || !strings.Contains(err.Error(), "NOTIFCO_DEFAULT_TERM") {
		t.Errorf("bad term accepted: %v", err)
	}
}
