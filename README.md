# MuslimSalat for Discord

**Prayer times from your local mosque's own timetable, adhan reminders in any channel, and the Quran in 100+ translations.**
Free and open source, with no votes, no paywall and no premium tier.

[**Add to your server**](https://discord.com/oauth2/authorize?client_id=1580998021397618730&scope=bot+applications.commands&permissions=52224) · [muslimsalat.com](https://muslimsalat.com) · [globalquran.com](https://globalquran.com)

> The live bot also redirects `https://discord.muslimsalat.com/invite` to this link.

---

## What it does

| | Command | What you get |
|---|---|---|
| 🕌 | `/prayertimes [place] [date]` | Today's (or any day's) six times, with the next prayer marked and a live countdown. On Friday, Dhuhr shows as Jumu'ah. In Ramadan it adds Imsak and Iftar. |
| ⏳ | `/nextprayer [place]` | The next prayer, when it starts and how long until then. |
| 🧭 | `/qibla [place]` | Bearing from true north, the compass point and the distance to the Kaaba, drawn on MuslimSalat's astrolabe compass. |
| 🌙 | `/ramadan [place]` | During Ramadan: the day count, today's Suhoor end (Imsak and Fajr) and Iftar, and tomorrow's times. Before it: the expected start date and the first day's times. |
| 📅 | `/hijri [date]` | The Hijri date, with the server's moon-sighting adjustment. |
| 📖 | `/quran 2:255 [translation]` | Arabic and a translation, up to 10 ayahs. **◀ ▶** buttons move through the passage and on into the next surah. |
| 📚 | `/tafsir 2:255` | Al-Muyassar, al-Jalalayn or al-Baghawi (Arabic). |
| 🔊 | `/recite 2:255` · `/recite 67` | Ayahs as audio files that play in the chat (up to 5), or a whole surah. There are 40+ reciters. |
| 🔔 | `/remindme on [place] [prayers] [adhan]` | **Your own reminders:** a direct message at each prayer, wherever you are on Discord, with the adhan attached to play (Fajr's own adhan at Fajr). Choose the opening 30 seconds (default), the full adhan or no audio. You can also add a notice before each prayer, and Suhoor and Iftar in Ramadan. `/remindme test` sends a sample, `/remindme off` stops them. |
| 📍 | `/myplace London` | Saves your own city. Your commands then use it in every server and in DMs. |
| ❓ | `/help` | What it does and how to set it up. |

**Admins** (Manage Server) set it up with `/settings`:

| | |
|---|---|
| `/settings place London [method] [asr]` | The server's place. Leave the method and Asr empty to follow the local mosque. |
| `/settings reminders channel:#adhan [role] [prayers] [before] [ramadan] [suhoor] [kahf] [place]` | Posts a reminder in that channel at each prayer, with an optional role mention. Each channel can have its own city, for example `#adhan-london` and `#adhan-manchester`. You can also choose a notice before each prayer, the Ramadan Suhoor reminder (15, 30, 45 or 60 minutes before Imsak) and a Friday reminder to read Surah al-Kahf. |
| `/settings stop #channel` | Stops the reminders in that channel. |
| `/settings daily-verse #channel [hour] [translation]` | Posts one ayah a day at the server's local hour. |
| `/settings language` · `translation` · `hijri` · `clock` | Sets the language of posts, the Quran translation, the Hijri adjustment (±2 days) and a 12 or 24 hour clock. |
| `/settings show` · `/settings test #channel` | `show` lists everything. `test` posts a sample at once, to check the bot's permissions. |

Ramadan follows the rules shared by all the MuslimSalat apps, as the MuslimSalat apps do. Suhoor gets a reminder and never an adhan. Iftar
is the Maghrib message, relabelled "Iftar — Maghrib", so it is one message and never two. Ramadan turns on and off by itself
from the Hijri date, with the server's moon-sighting adjustment.

The read commands also work when a member **installs the app to their account** (Discord's user install). They then work in
DMs and in servers that don't have the bot.

## Why another Islamic bot: what the popular ones do and lack

Checked on 11 December 2026 from the top.gg pages, the GitHub repositories and their issues:

| Bot | Servers (top.gg) | Prayer data | Reminders | Quran | Main gaps |
|---|---|---|---|---|---|
| [IslamBot](https://top.gg/bot/352815253828141056) ([source](https://github.com/galacticwarrior9/IslamBot)) | ~31,700 | Aladhan, with a method per user | **None.** The old reminder posted each adhan five times and was removed. | 100+ translations, tafsir, mushaf pages | Daily ayah requested since 2021 (#24, #90), no localisation (#43), translations broke (#66, #92), no next-ayah buttons (#75), no audio |
| [ImamBot](https://top.gg/bot/707458150894272585) | not shown | undocumented, defaults to Cupertino | none | text and voice recitation | prefix commands, looks dormant |
| [Athkar](https://top.gg/bot/1399336621987467335) | not shown | "multiple methods" | adhan alerts, Ramadan, Jumu'ah | daily verse | only Gulf and Middle East cities, prefix commands, an AI "ask-imam" |
| [Quran (4i8)](https://top.gg/bot/692060368780001300) ([source](https://github.com/4i8/QuranBot)) | ~4,100 | Aladhan for **one capital city per country** in 23 countries | basic | 133 reciters in voice | goes offline, reviews report it stops answering |
| [QuranBot (AurInfer)](https://top.gg/bot/1325751748807098408) | ~3,500 | none | none | surah audio, 24/7 radio | needs repeated top.gg votes to work, radio gets stuck |

What this bot does better, or that the others lack:

1. **The local mosque's timetable.** No other bot has it. MuslimSalat matches each place to its local mosque where one is known
   (London → Regent's Park Mosque, Manchester → Manchester Central Mosque, Birmingham → Birmingham Central Mosque), and otherwise
   uses the country's usual method. Every answer says whose timetable it is.
2. **Reliable adhan reminders in any channel, for anywhere in the world.** Each channel can have its own city and role, an
   optional notice beforehand, and Ramadan and Friday reminders. Each reminder is posted exactly once (see "Reminders at scale").
3. **Personal reminders with the adhan** (`/remindme`): each member gets a direct message at their own prayer times, with the
   adhan attached. Discord does not let a bot play sound by itself in a DM, so the message is the alert (Discord's notification
   sound and a phone notification) and the adhan is one tap away. Also **per-member places** (`/myplace`), for servers whose
   members live in many cities, and user install for DMs.
4. **One bot for times and Quran.** It has 100+ translations in about 70 languages, tafsir, recitation audio, a daily verse,
   and ◀ ▶ reading.
5. **Localised.** Prayer names, dates, the Hijri calendar and Ramadan wording come from muslimsalat.com's own reviewed
   translations in 39 languages, picked from each member's Discord language or set for the server. The translation follows the language.
6. **Free, with no votes and no paywall.** It is open source and slash commands only.

Recitation in voice channels was considered. Since 1 March 2026 Discord voice requires its DAVE end-to-end encryption.
No maintained Go library implements DAVE for sending audio yet: discordgo has none, and the third-party ports are scaffolds.
So `/recite` attaches the recitation instead, which plays in the chat on every device and never stalls the way voice "radio"
bots do. Voice can be added once a DAVE library for Go is mature.

## How it works

```
Discord ──HTTPS──▶ discord.muslimsalat.com/interactions ──▶ command handlers ──▶ cache ──▶ muslimsalat.com (v5 API)
                                                                              └──▶ api.globalquran.com
scheduler (one container at a time) ──▶ plan from cached timetables ──▶ Discord REST: post reminders
gateway (one connection per shard) ──▶ presence, "removed from server" cleanup
```

- **Commands arrive over HTTP** at the app's Interactions Endpoint URL (`/interactions`, Ed25519-verified). However many servers
  add the bot, commands need no sharding, and a deploy can run two containers side by side. Until the endpoint URL is set,
  commands come over the gateway and are handled the same way.
- **Prayer times** follow the MuslimSalat apps' data rules:
  - `/{place}/monthly.json?date=YYYY-MM-01&ramadan=1` is fetched with the bot's own key in `X-API-Key`.
  - `method` and `asr` are sent **only** when an admin chose them.
  - A place a member types, or saves with `/myplace`, always gets that place's local mosque.
  - Times are wall-clock times in the place's `timezone_name`, turned into instants with the zone database, so DST is correct
    everywhere (tests cover London, New York, Sydney, Auckland, Honolulu and Karachi, the spring-forward gap and the repeated autumn hour).
- **Quran** comes from the same Global Quran endpoints the MCP servers use: `/v1/quran` (editions), `/v1/surah` (surahs),
  `/v1/ayah/{ref}/{editions}`, `/v1/surah/{n}/{editions}` and `/v2/list/recitor`. Audio comes from `audio.globalquran.com`.

### Reminders at scale

- A month of times is fetched once per **distinct timetable**: a place, plus a method and Asr only if an admin chose them. That
  month is kept in memory and in SQLite, refreshed weekly, and reused by every server in that city. 5,000 servers in five cities
  cost five API calls a month (`TestManyGuildsShareTimetables`). If the API is down, the stored month is used.
- The scheduler plans every event of the next 26 hours, sorted by time. It rebuilds the plan every hour and within 10 seconds
  of any settings change, and sleeps until the next event in between. The API is never called per server or per minute.
- Every event has a stable ID (`channel:date:prayer`), which is recorded in SQLite **before** the message is posted. A restart,
  a replan, or the old and new containers overlapping during a deploy can never post the same reminder twice
  (`TestRunnerPostsEachEventOnce` runs two schedulers against one database for 36 simulated hours).
- Posts go through a 40 per second limiter, under Discord's 50. A reminder more than 10 minutes late, because the bot was down,
  is skipped rather than posted stale.
- If a channel is deleted, or the bot is removed from the server, its reminders stop. A permissions refusal stops them only
  after five in a row, so an admin has time to fix it.
- The adhan for personal reminders is fetched from muslimsalat.com at start-up and kept in memory, as the full recording and a
  30-second clip cut at MP3 frame boundaries (`internal/adhan`). The clip is attached by default, so each reminder is about
  half a megabyte rather than three.
- Only the process holding `DATA_DIR/leader.lock` posts reminders and keeps the gateway open. During a deploy the new container
  answers commands at once and takes over reminders when the old one exits.

### What it stores

It keeps each server's settings and reminders, members' `/myplace` (a place name or coordinates) and `/remindme` settings
(with the ID of the direct-message channel), cached timetables, and a
72-hour record of posted reminders. It keeps no messages and no member lists, and has no message content intent. See [PRIVACY.md](PRIVACY.md).

## Run it

| Variable | |
|---|---|
| `DISCORD_TOKEN`, `DISCORD_APP_ID`, `DISCORD_PUBLIC_KEY` | From the Discord developer portal (Bot token, Application ID, Public Key) |
| `MUSLIMSALAT_API_KEY` | The bot's MuslimSalat key (`ms_discord_…`), from migration `000048_muslimsalat_discord_keys` |
| `GLOBALQURAN_API_KEY` | The bot's Global Quran key (`gq_discord_…`), from the same migration |
| `DATA_DIR` | Where the SQLite database and lock live (default `/data`) |
| `PORT` | HTTP port (default 8080): `/interactions`, `/health`, `/invite` |
| `SUPPORT_URL` | Optional: a support server invite, shown in `/help` |
| `TEST_GUILD_ID` | Optional: commands are also registered in this server, where they appear at once |
| `REGISTER_COMMANDS`, `GATEWAY`, `REMINDERS` | `0` turns each off (the deploy's trial container uses all three) |

```bash
go test -race ./...                              # unit tests, with fakes for both APIs and for Discord
go test -tags live -run Live -v ./internal/bot/  # the handlers against the real APIs (no Discord needed)
DISCORD_TOKEN=… DISCORD_APP_ID=… DISCORD_PUBLIC_KEY=… DATA_DIR=./data go run .
```

To refresh the words copied from muslimsalat.com, run `python3 tools/locales.py ../v5/internal/i18n`. The bot's own sentences
are in `internal/i18n/bot.txt`. A language file may translate any of them.

## Deploy

It deploys like the MCP server: same server, same `globalquran` Docker network, its own Traefik host.

- **Dockerfile**: a multi-stage build, Alpine with `tzdata`, a non-root user, `/data` as a volume, and a health check.
- **`deploy/deploy.sh IMAGE`**:
  1. Checks the keys' prefixes.
  2. Starts a trial container and waits for it to pass its health check.
  3. Starts the new container on `discord.muslimsalat.com` with the `muslimsalat-discord-data` volume.
  4. Waits until it is healthy, then stops the old one, which finishes posting and releases the lock.
  5. Confirms the new one has taken over the reminders.

  `deploy.sh - off` removes the containers and keeps the data volume.
- **CI**: `.github/workflows/ci.yml` runs gofmt, vet and `go test -race`, then pushes `ghcr.io/muslimsalat/muslimsalat-discord`
  on `main`. `.github/workflows/deploy.yml` deploys by hand over SSH; the secrets go over SSH's standard input, never on a command
  line. `.gitlab-ci.yml` is the same pipeline, in case the repository is mirrored into the globalquran GitLab group like the MCP server.

## Listing text (top.gg, discord.com app directory, discordbotlist)

**Name:** MuslimSalat

**Short description** (under 140 characters):
> Prayer times from your local mosque's timetable, adhan reminders in any channel, Ramadan, Qibla and the Quran in 100+ translations.

**Tags:** Islam, Muslim, Prayer Times, Quran, Religion, Utility, Ramadan

**Long description:**

> **Prayer times you can trust, and the Quran, in one free bot.**
>
> MuslimSalat uses your **local mosque's own timetable** wherever there is one: London follows Regent's Park Mosque and
> Manchester follows Manchester Central Mosque. Everywhere else it uses your country's usual method. Every answer tells you whose
> times they are.
>
> 🔔 **Your own reminders, with the adhan.** `/remindme on` and the bot messages you at every prayer time for your city, with the adhan to play.
> 🕌 **Adhan reminders in any channel.** Mention a role if you like, give each channel its own city, and add a notice before each prayer.
> 🌙 **Ramadan.** A Suhoor reminder before Imsak, Iftar at Maghrib, a day counter, and an adjustment for local moon sighting.
> 📖 **Quran.** Read any ayah in Arabic with 100+ translations in about 70 languages, with ◀ ▶ to keep reading.
> 📚 **Tafsir.** Al-Muyassar, al-Jalalayn and al-Baghawi.
> 🔊 **Recitation.** Ayahs and whole surahs from 40+ reciters, playing right in the chat.
> ✨ **A verse of the day** posted in a channel of your choice, and a Friday reminder to read Surah al-Kahf.
> 🧭 **Qibla** with a compass, the **Hijri date**, and the **next prayer** with a live countdown.
> 📍 **`/myplace`** saves your own city, so members in different countries each see their own times. It also works in DMs
> when you add the app to your account.
> 🌍 Prayer names, dates and Ramadan words in 39 languages.
>
> **Set up in a minute:** `/settings place London`, then `/settings reminders channel:#adhan`.
> No votes, no paywall, no premium. It is open source and run by MuslimSalat.com and GlobalQuran.com.

**Links:** website `https://muslimsalat.com`, source `https://github.com/MuslimSalat/muslimsalat-discord`,
privacy `https://github.com/MuslimSalat/muslimsalat-discord/blob/main/PRIVACY.md`,
terms `https://github.com/MuslimSalat/muslimsalat-discord/blob/main/TERMS.md`.

### Invite link format

```
https://discord.com/oauth2/authorize?client_id=<DISCORD_APP_ID>&scope=bot+applications.commands&permissions=52224
```

`52224` is View Channel (1024) + Send Messages (2048) + Embed Links (16384) + Attach Files (32768), all the bot needs.
For a role to be pinged, the role must allow anyone to mention it; the bot does not ask for Mention Everyone. For a user
install, turn on "User Install" in the portal and use the link the portal gives (`integration_type=1`).

## License

Apache 2.0 ([LICENSE](LICENSE)). The "MuslimSalat" and "Global Quran" names and logos are not part of that license.
Quran text, translations and recitations are served by Global Quran under their own terms.
