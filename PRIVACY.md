# Privacy: MuslimSalat Discord bot

Last updated 11 December 2026.

This page covers the MuslimSalat bot for Discord, run by MuslimSalat.com (contact: info@globalquran.com).

## What the bot keeps

| What | Why | How long |
|---|---|---|
| A server's ID and the settings its admins chose: place, method, Asr, language, translation, Hijri adjustment, clock | To answer and post in that server | Until the settings are changed, or the bot is removed from the server |
| Each reminder's channel ID, the role ID to mention, and its options | To post the reminders | Until `/settings stop`, until the channel is deleted, or until the bot is removed |
| The daily-verse channel ID, hour and translation | To post the verse | Until `/settings daily-verse-off`, or until the bot is removed |
| Your Discord user ID and the place you saved with `/myplace` | So your commands use your place | Until `/myplace forget:true` |
| Your Discord user ID, the ID of our direct-message channel with you, your place and your `/remindme` choices | To send you prayer reminders | Until `/remindme off`, or until Discord no longer lets the bot message you |
| Cached prayer timetables (by place, not by person) | To avoid calling the API for every server | About two months |
| IDs of reminders already posted | So nothing is posted twice | 72 hours |

The bot does **not** read messages: it has no message content access. It does not keep member lists, and it does not
sell or share any of this.

## What is sent to other services

To answer, the bot asks the MuslimSalat API (muslimsalat.com) for prayer times for a **place**: the place you typed, your saved
place, or the server's place. It asks the Global Quran API (globalquran.com) for Quran text and audio. Your Discord identity is
not sent to either.

## Deleting your data

Use `/myplace forget:true` to delete your saved place, and `/remindme off` to delete your reminder settings. Removing the bot from a server deletes that server's settings and reminders.
For anything else, write to info@globalquran.com.
