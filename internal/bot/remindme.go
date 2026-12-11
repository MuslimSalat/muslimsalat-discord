package bot

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/MuslimSalat/muslimsalat-discord/internal/prayer"
	"github.com/MuslimSalat/muslimsalat-discord/internal/schedule"
	"github.com/MuslimSalat/muslimsalat-discord/internal/store"
)

// cmdRemindMe is a member's own subscription: a direct message at each prayer, with the adhan attached.
// Discord does not let a bot play sound in a direct message, so the message itself is the alert (Discord's
// notification sound and a phone notification), and the adhan is an audio file to press play on.
func (b *Bot) cmdRemindMe(ctx context.Context, r *req) (*Reply, error) {
	if r.userID == "" {
		return nil, uerr("Discord did not say who you are.")
	}
	lang := r.lang
	switch r.sub {
	case "off":
		ok, err := b.Store.DeleteUserReminder(r.userID)
		if err != nil {
			return nil, err
		}
		if !ok {
			return &Reply{Content: lang.T("bot.remindme_none"), Ephemeral: true}, nil
		}
		return &Reply{Content: lang.T("bot.remindme_stopped"), Ephemeral: true}, nil

	case "show":
		u, ok, err := b.Store.UserReminder(r.userID)
		if err != nil {
			return nil, err
		}
		if !ok {
			return &Reply{Content: lang.T("bot.remindme_none"), Ephemeral: true}, nil
		}
		return &Reply{Content: b.remindSummary(ctx, r, u), Ephemeral: true}, nil

	case "test":
		u, ok, err := b.Store.UserReminder(r.userID)
		if err != nil {
			return nil, err
		}
		if !ok {
			return &Reply{Content: lang.T("bot.remindme_none"), Ephemeral: true}, nil
		}
		if err := b.sendSample(ctx, u, lang.T("bot.test_note")); err != nil {
			return nil, uerr("%s", lang.T("bot.remindme_cannot_dm", err.Error()))
		}
		return &Reply{Content: lang.T("bot.remindme_test_ok"), Ephemeral: true}, nil
	}

	// "on": create or change the subscription; options not given keep their values
	u, exists, err := b.Store.UserReminder(r.userID)
	if err != nil {
		return nil, err
	}
	if !exists {
		u = store.UserReminder{UserID: r.userID, Prayers: store.DefaultPrayers, Ramadan: true, Suhoor: 30, Adhan: "clip"}
	}
	u.Lang = r.lang.Code
	if r.has("place") {
		k, err := keyFromOptions(r)
		if err != nil {
			return nil, err
		}
		u.Place, u.Method, u.Asr = k.Place, k.Method, k.Asr
	} else if r.has("method") || r.has("asr") {
		m, err := prayer.CleanMethod(r.str("method"))
		if err != nil {
			return nil, uerr("%s", err.Error())
		}
		a, err := prayer.CleanAsr(r.str("asr"))
		if err != nil {
			return nil, uerr("%s", err.Error())
		}
		if r.has("method") {
			u.Method = m
		}
		if r.has("asr") {
			u.Asr = a
		}
	}
	if u.Place == "" { // the member's saved place, else this server's
		if p, _ := b.Store.UserPlace(r.userID); p != "" {
			u.Place = p
		} else if r.guild.Place != "" {
			u.Place, u.Method, u.Asr = r.guild.Place, r.guild.Method, r.guild.Asr
			u.Clock24 = r.guild.Clock24
		}
	}
	if u.Place == "" {
		return nil, uerr("Which city? Add `place:` (a city, or latitude,longitude), for example `/remindme on place:London`.")
	}
	if r.has("prayers") {
		if u.Prayers, err = parsePrayers(r.str("prayers")); err != nil {
			return nil, err
		}
	}
	u.PreMinutes = r.integer("before", u.PreMinutes)
	u.Ramadan = r.boolean("ramadan", u.Ramadan)
	u.Suhoor = r.integer("suhoor", u.Suhoor)
	if a := r.str("adhan"); a != "" {
		u.Adhan = a
	}
	k := prayer.Key{Place: u.Place, Method: u.Method, Asr: u.Asr}
	w, err := b.check(ctx, k)
	if err != nil {
		return nil, err
	}
	if b.Discord == nil {
		return nil, uerr("Direct messages are not available.")
	}
	ch, err := b.Discord.UserChannelCreate(r.userID)
	if err != nil {
		return nil, uerr("%s", lang.T("bot.remindme_cannot_dm", err.Error()))
	}
	u.DMChannelID = ch.ID
	// a first message proves the bot may write to this member, before anything is saved
	welcome := &discordgo.MessageSend{Embeds: []*discordgo.MessageEmbed{{
		Title: AdhanIcon + " " + lang.T("bot.remindme_welcome_title"), Color: Gold,
		Description: lang.T("bot.remindme_welcome", prayersText(lang, u.Prayers), w.Info.Name, w.Info.MethodName),
		Footer:      &discordgo.MessageEmbedFooter{Text: "muslimsalat.com", IconURL: IconURL},
	}}, AllowedMentions: &discordgo.MessageAllowedMentions{}}
	if _, err := b.Discord.ChannelMessageSendComplex(ch.ID, welcome); err != nil {
		return nil, uerr("%s", lang.T("bot.remindme_cannot_dm", err.Error()))
	}
	if err := b.Store.PutUserReminder(u); err != nil {
		return nil, err
	}
	if r.has("place") {
		_ = b.Store.SetUserPlace(r.userID, u.Place) // the same place for /prayertimes and the rest
	}
	return &Reply{Content: lang.T("bot.remindme_on") + "\n" + b.remindSummary(ctx, r, u), Ephemeral: true}, nil
}

func (b *Bot) remindSummary(ctx context.Context, r *req, u store.UserReminder) string {
	lang := r.lang
	k := prayer.Key{Place: u.Place, Method: u.Method, Asr: u.Asr}
	var sb strings.Builder
	place, timetable := u.Place, ""
	now := b.now()
	t, err := b.Times.Window(ctx, k, now.Add(-24*time.Hour), now.Add(48*time.Hour))
	if err == nil {
		place, timetable = t.Info.Name, t.Info.MethodName
	}
	sb.WriteString(lang.T("bot.remindme_summary", prayersText(lang, u.Prayers), place))
	if timetable != "" {
		sb.WriteString("\n" + lang.T("bot.times_by", timetable) + timetableNote(k))
	}
	sb.WriteString("\n" + lang.T("bot.remindme_adhan_"+u.Adhan))
	if u.PreMinutes > 0 {
		sb.WriteString("\n" + lang.T("bot.reminders_before", u.PreMinutes))
	}
	if u.Ramadan {
		sb.WriteString("\n" + lang.T("bot.reminders_ramadan", u.Suhoor))
	}
	if err == nil {
		if n, ok := nextPrayer(t.Days, now, b.hijriFn(t.Days, 0)); ok {
			sb.WriteString("\n" + lang.T("bot.reminders_next", prayerTitle(lang, n.label, n.name), lang.Time(n.at, u.Clock24), fmt.Sprintf("<t:%d:R>", n.at.Unix())))
		}
	}
	sb.WriteString("\n-# " + lang.T("bot.remindme_tip"))
	return sb.String()
}

// sendSample sends the member a reminder for their next prayer now, as it will look.
func (b *Bot) sendSample(ctx context.Context, u store.UserReminder, note string) error {
	k := prayer.Key{Place: u.Place, Method: u.Method, Asr: u.Asr}
	now := b.now()
	t, err := b.Times.Window(ctx, k, now.Add(-24*time.Hour), now.Add(48*time.Hour))
	if err != nil {
		return err
	}
	n, ok := nextPrayer(t.Days, now, b.hijriFn(t.Days, 0))
	if !ok {
		return fmt.Errorf("no upcoming prayer")
	}
	ev := schedule.Event{ID: "test", At: n.at, Time: n.at, Kind: schedule.KindPrayer, ChannelID: u.DMChannelID, UserID: u.UserID,
		Adhan: u.Adhan, Prayer: n.name, Label: n.label, Place: t.Info.Name, Query: u.Place, Timetable: t.Info.MethodName, Location: t.Loc,
		Guild: store.Guild{Lang: u.Lang, Clock24: u.Clock24}}
	msg := (&Sender{Bot: b}).Render(ctx, ev)
	msg.Content = "-# " + note
	_, err = b.Discord.ChannelMessageSendComplex(u.DMChannelID, msg)
	return err
}
