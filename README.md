# notifco

Get a DM the moment a full University of Waterloo course section has a seat open up.

[![Add to Discord](https://img.shields.io/badge/Add%20to%20Discord-5865F2?style=for-the-badge&logo=discord&logoColor=white)](https://discord.com/oauth2/authorize?client_id=1558968102463471638&scope=bot+applications.commands&permissions=3072)
[![CI](https://github.com/vhzhen/notifco/actions/workflows/ci.yml/badge.svg)](https://github.com/vhzhen/notifco/actions/workflows/ci.yml)
[![MIT](https://img.shields.io/badge/license-MIT-blue)](./LICENSE)

## Quickstart

**[→ Add notifco to your server](https://discord.com/oauth2/authorize?client_id=1558968102463471638&scope=bot+applications.commands&permissions=3072)**

Then, in any channel:

```
/search MATH 135            every section with live seat counts
/watch MATH 135 LEC 002     get DMed when that section frees up
/watchlist                  what you're watching
/unwatch MATH 135           stop
/unwatchall                 stop watching everything
/term W27                   switch which term you search and watch in
```

**Terms.** `/search`, `/watch` and `/unwatch` work in one term at a time. By default that's the newest term UW has published a schedule for, so right after next term's schedule comes out you're already looking at it. Run `/term` to see which terms are open and `/term F26` (or `Fall 2026`, `1269`) to switch; `/term default` goes back. Your `/watchlist` and alerts always cover every term.

Each section shows its fill, its 4-digit class number (the one you enter on Quest) and, indented underneath, when it meets. Courses with more than 20 sections get **Previous / Next** buttons (MATH 135 has 25):

> **MATH 135 - Algebra for Honours Mathematics [Fall 2026]**
> **25 sections** · 25 open · 0 full
>
> **Lectures**
> `LEC 001` ▰▰▰▰▰▰▱▱ `90/120` · `5986`
> &nbsp;&nbsp;&nbsp;&nbsp;↳ 8:30 AM - 9:20 AM · Monday, Wednesday, Friday
> `LEC 002` ▰▰▰▰▰▰▰▱ `109/120` · `6254`
> &nbsp;&nbsp;&nbsp;&nbsp;↳ 9:30 AM - 10:20 AM · Monday, Wednesday, Friday
> `LEC 001` ▰▰▰▰▰▰▰▱ `100/120` · `6112`
> &nbsp;&nbsp;&nbsp;&nbsp;↳ 8:30 AM - 9:50 AM · Tuesday, Thursday
> &nbsp;&nbsp;&nbsp;&nbsp;↳ Reserve: 1A AFM students
> &nbsp;&nbsp;&nbsp;&nbsp;↳ Reserve: Year 1 students

A section that meets at several times gets one line per time, and one with no scheduled time says `Time TBA` (or `Online`). When UW lists reserved seats (e.g. for first-year students of a program), each appears on its own `Reserve:` line.

Three things to know:

- **Turn on DMs from server members**, or the alert can't reach you. Server settings → Privacy Settings. If DMs are closed, notifco falls back to mentioning you in the channel without naming the course.
- **Alerts fire on full → open only.** Watching a section that already has seats stays quiet until it fills and frees again. That's the point: it tells you about *changes*.
- **Seat counts are a best-effort snapshot.** Quest is authoritative — verify before you rely on it. If UW's API stops answering, replies say so and show when the counts were last updated, rather than passing off old numbers as live.

No account, no signup. Replies are private to you.

## Why it exists

[UWFlow](https://github.com/UWFlow/uwflow) already has this feature, but it rides on a nightly importer: cron fires once a day and the sweep takes ~4 hours, so you hear about an open seat **up to ~28 hours later**. A seat that opens and gets retaken within a day often never gets reported.

notifco targets **under 60 seconds**.


## How it works

```
UW Open Data API v3  ──poll only watched courses, adaptive 15s–4m──┐
                                                                   ▼
                        differ: fires on full→open edge, Redis CAS (atomic)
                                                                   │
                        outbox: Postgres, SKIP LOCKED, retries, dead-letter
                                                                   │
                                                          DM ──► you
```

One request returns **every section of a course**, so watching three sections of CS 341 costs one request, not three. Detection state lives in Redis; delivery is a Postgres outbox keyed `UNIQUE(subscription_id, transition_id)`, which makes it exactly-once across restarts and crashes.

Full design in [DESIGN.md](./DESIGN.md). The UWFlow teardown that informed it is in [NOTES.md](./NOTES.md). Live API measurements are in [VERIFIED.md](./VERIFIED.md).

## Data and privacy

Seat counts, times and course titles come from the public [UW Open Data API v3](https://openapi.data.uwaterloo.ca/api-docs/), whose stated scope is publicly visible data only.

**Reserve notes come from a second source.** Lines like `Reserve: Year 1 Math Students` are not in that API (a class there has sixteen fields and none holds them), so notifco reads them from UW's public [Schedule of Classes](https://classes.uwaterloo.ca/) page. Be clear about what that is:

- It is an HTML page, not an API, and it publishes no terms of use and no `robots.txt` (that URL returns 404). No login is involved.
- notifco is deliberately gentle with it: only when someone runs `/search`, one request per course (not per section), at most one request per second across everyone, results cached for 6 hours (failures for 5 minutes), identical concurrent lookups share one request, and an honest `notifco` User-Agent linking to this repo.
- It is optional and never required. If the page is slow, down, or its layout changes, `/search` still works and says "Reserve notes are unavailable right now".
- To turn it off entirely, set `NOTIFCO_SCHEDULE_NOTES=false`. It is also always off with the mock source, so CI and local development never contact it.

Silence is not permission. If UW objects to this, disable it and open an issue.

**Nothing behind a login is touched**: no Quest scraping, no credentials, no SourceAPI. The only thing stored about you is your Discord user ID, the sections you chose to watch, and the term you picked with `/term`. `/unwatch` removes the subscription and cancels any undelivered alert; `/unwatchall` does that for every section you watch. Reserve notes are never stored.

UWFlow is MIT licensed and was read as a reference only; no code, SQL, or templates were copied.

## Configuration

Environment variables only — see [.env.sample](./.env.sample) for the full list with comments. The ones you'll actually touch:

| Variable | Default | |
|---|---|---|
| `DISCORD_TOKEN` | — | required |
| `DISCORD_APP_ID` | — | required |
| `DISCORD_GUILD_ID` | — | set for instant command registration while developing |
| `UW_API_KEY` | — | required. notifco refuses to start without it; it never falls back to sample data |
| `NOTIFCO_SOURCE` | `uwapi` | `mock` runs on built-in sample data for local development. It requires `DISCORD_GUILD_ID` and labels every reply as sample data |
| `NOTIFCO_POLL_INTERVAL` | `60s` | bounds detection lag. Courses with a full watched section poll every `NOTIFCO_HOT_INTERVAL` (15s) |
| `NOTIFCO_MAX_INTERVAL` | `4m` | how far polling of a quiet watched course may widen; any enrolment change snaps it back |
| `NOTIFCO_RATE_LIMIT` | `120` | upstream req/min. UW documents 120; ~266/min measured sustained with no throttling. Raise it to watch more courses — the client halves its own rate on a 429 and recovers, so it self-corrects |
| `NOTIFCO_MAX_COURSES_PER_USER` | `25` | most distinct courses one person can watch, so nobody can use up the shared request budget. `0` disables it |
| `NOTIFCO_COOLDOWN` | `30m` | suppresses repeat alerts on a flapping section |
| `NOTIFCO_SCHEDULE_NOTES` | `true` | show `Reserve:` notes, read from UW's public schedule page (a second source, see [Data and privacy](#data-and-privacy)). `false` disables it |

Prometheus metrics and `/healthz` on `:9090`. `/metrics` is unauthenticated by design — keep it on localhost.

## License

MIT — see [LICENSE](./LICENSE).
