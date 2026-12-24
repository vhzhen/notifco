# notifco

A Discord bot that tells you when a full University of Waterloo course section gets an open seat.

[![Add to Discord](https://img.shields.io/badge/Add%20to%20Discord-5865F2?style=for-the-badge&logo=discord&logoColor=white)](https://discord.com/oauth2/authorize?client_id=1558968102463471638&scope=bot+applications.commands&permissions=3072)
[![DM Directly](https://img.shields.io/badge/DM%20Directly-5865F2?style=for-the-badge&logo=discord&logoColor=white)](https://discord.com/users/1558968102463471638)
[![CI](https://github.com/vhzhen/notifco/actions/workflows/ci.yml/badge.svg)](https://github.com/vhzhen/notifco/actions/workflows/ci.yml)
[![MIT](https://img.shields.io/badge/license-MIT-blue)](./LICENSE)

<p align="center">
  <img src="./docs/images/course-search.png" alt="notifco showing UW course sections, seat counts, class numbers, meeting times, and reserve information in Discord" width="700">
</p>

## Get started

1. **[Add notifco to a Discord server](https://discord.com/oauth2/authorize?client_id=1558968102463471638&scope=bot+applications.commands&permissions=3072)**, or **[open its profile](https://discord.com/users/1558968102463471638)** and click **Message**. The Message button appears when you share a server with notifco.
2. Run a command in a server channel or in your DM with the bot:

```text
/search MATH 135            show sections and seat counts
/watch MATH 135 LEC 002     alert me when this section opens
/watchlist                  show everything I am watching
/unwatch MATH 135           stop watching a course
/unwatchall                 stop watching everything
/term W27                   choose a different term
/help                       show this command list
```

No separate account or signup is needed. Command replies are private to you.

## Before you watch

- **Allow DMs from server members.** Otherwise, notifco cannot send the alert. You can change this under the server's **Privacy Settings**. If your DMs are closed, notifco mentions you in the channel where you started the watch without revealing the course.
- **Alerts happen only when a section changes from full to open.** If a section already has space when you watch it, notifco waits until it fills and opens again.
- **Check Quest before making a decision.** Seat counts are snapshots from UW's API. If the API is unavailable, notifco tells you and shows when the data was last updated.

By default, notifco uses the newest term with a published UW schedule. Use `/term` to see available terms, `/term F26` to switch, or `/term default` to return to the default. Your watchlist and alerts can include sections from several terms.

Search results include each section's seat count, meeting times, and 4-digit Quest class number. They also show reserve information when UW publishes it.

## Data and privacy

Course information comes from the public [UW Open Data API](https://openapi.data.uwaterloo.ca/api-docs/). Reserve notes come from UW's public [Schedule of Classes](https://classes.uwaterloo.ca/) because the API does not include them.

notifco does not access Quest, UW accounts, passwords, or private student data. It stores only:

- your Discord user ID;
- the sections you watch;
- the term you selected.

`/unwatch` and `/unwatchall` remove subscriptions and cancel alerts that have not been sent. Reserve notes are not stored.

The reserve-note lookup is optional, rate-limited, and cached. If it fails, search still works without reserve notes. Self-hosters can disable it with `NOTIFCO_SCHEDULE_NOTES=false`.

## Self-hosting

Configuration uses environment variables. Copy [.env.sample](./.env.sample) to `.env` for the complete list and setup comments.

| Variable | Default | Purpose |
|---|---:|---|
| `DISCORD_TOKEN` | — | Required Discord bot token |
| `DISCORD_APP_ID` | — | Required Discord application ID |
| `DISCORD_GUILD_ID` | — | Development only; registers commands instantly in one server |
| `UW_API_KEY` | — | Required UW Open Data API key |
| `NOTIFCO_SOURCE` | `uwapi` | Use `mock` only for labelled local sample data |
| `NOTIFCO_POLL_INTERVAL` | `60s` | Normal polling interval |
| `NOTIFCO_MAX_INTERVAL` | `4m` | Longest interval for a quiet course |
| `NOTIFCO_RATE_LIMIT` | `120` | Maximum upstream requests per minute |
| `NOTIFCO_MAX_COURSES_PER_USER` | `25` | Course limit per user; `0` removes the limit |
| `NOTIFCO_COOLDOWN` | `30m` | Minimum time between repeat alerts |
| `NOTIFCO_SCHEDULE_NOTES` | `true` | Enables reserve notes from the public schedule page |

`UW_API_KEY` is always required for live data. notifco never silently switches to sample data. Mock mode also requires `DISCORD_GUILD_ID`, so sample commands remain in one development server.

Prometheus metrics are available at `/metrics`, and health checks at `/healthz`, on port `9090`. Metrics have no authentication, so keep this port bound to localhost.

## Technical details

Full sections with active watchers are checked every 15 seconds by default. Other watched courses are checked less often, up to the configured 4-minute maximum. Alerts are recorded before delivery and retried if Discord is temporarily unavailable.

See [DESIGN.md](./DESIGN.md) for the architecture, [NOTES.md](./NOTES.md) for the UWFlow research, and [VERIFIED.md](./VERIFIED.md) for live API measurements.

## License

[MIT](./LICENSE)
