package bot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/bwmarrin/discordgo"

	"github.com/MuslimSalat/muslimsalat-discord/internal/i18n"
	"github.com/MuslimSalat/muslimsalat-discord/internal/prayer"
	"github.com/MuslimSalat/muslimsalat-discord/internal/quran"
	"github.com/MuslimSalat/muslimsalat-discord/internal/schedule"
)

// Sender posts scheduled events in their channels (schedule.Sender).
type Sender struct {
	Bot *Bot

	mu      sync.Mutex
	denied  map[string]int // channel → posts refused in a row
	MaxDeny int            // after this many refusals in a row the channel's reminders stop (default 5)
}

// Discord error codes that mean the channel will not come back.
const (
	codeUnknownChannel   = 10003
	codeUnknownGuild     = 10004
	codeMissingAccess    = 50001
	codeMissingPerms     = 50013
	codeCannotSendInVoic = 50008
	codeCannotDMUser     = 50007 // the member closed DMs or no longer shares a server with the bot
)

func (s *Sender) Send(ctx context.Context, e schedule.Event) error {
	msg := s.Render(ctx, e)
	if msg == nil {
		return nil
	}
	_, err := s.Bot.Discord.ChannelMessageSendComplex(e.ChannelID, msg, discordgo.WithContext(ctx))
	return s.classify(e.ChannelID, err)
}

func (s *Sender) classify(channel string, err error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.denied == nil {
		s.denied = map[string]int{}
	}
	if err == nil {
		delete(s.denied, channel)
		return nil
	}
	var re *discordgo.RESTError
	if !errors.As(err, &re) {
		return err
	}
	code := 0
	if re.Message != nil {
		code = re.Message.Code
	}
	switch {
	case code == codeUnknownChannel || code == codeUnknownGuild || code == codeCannotSendInVoic || re.Response != nil && re.Response.StatusCode == http.StatusNotFound:
		delete(s.denied, channel)
		return fmt.Errorf("%w: %v", schedule.ErrGone, err)
	case code == codeMissingAccess || code == codeMissingPerms || code == codeCannotDMUser || re.Response != nil && re.Response.StatusCode == http.StatusForbidden:
		// permissions can be fixed by an admin, so stop only after several refusals in a row
		s.denied[channel]++
		max := s.MaxDeny
		if max == 0 {
			max = 5
		}
		if s.denied[channel] >= max {
			delete(s.denied, channel)
			return fmt.Errorf("%w: %v", schedule.ErrGone, err)
		}
	}
	return err
}

func eventLang(e schedule.Event) *i18n.Lang {
	return i18n.Get(langCode(e.Guild))
}

// Render writes the message for an event.
func (s *Sender) Render(ctx context.Context, e schedule.Event) *discordgo.MessageSend {
	lang := eventLang(e)
	h24 := e.Guild.Clock24
	foot := &discordgo.MessageEmbedFooter{Text: lang.T("bot.times_by", e.Timetable) + " · muslimsalat.com", IconURL: IconURL}
	if e.RamadanDay > 0 {
		foot.Text = "🌙 " + lang.T("bot.ramadan_day", e.RamadanDay) + " · " + foot.Text
	}
	em := &discordgo.MessageEmbed{Color: Gold, Footer: foot, URL: placeURL(prayer.Key{Place: e.Query})}
	switch e.Kind {
	case schedule.KindPrayer:
		title := prayerTitle(lang, e.Label, e.Prayer)
		if e.Prayer == prayer.Sunrise {
			em.Title = "🌅 " + title
			em.Description = lang.T("bot.sunrise_now", lang.Time(e.Time.In(e.Location), h24), e.Place)
		} else {
			em.Title = AdhanIcon + " " + title
			em.Description = lang.T("bot.prayer_now", title, e.Place, lang.Time(e.Time.In(e.Location), h24))
			if e.Label == "jumuah" {
				em.Description += "\n" + lang.T("bot.jumuah_note")
			}
			if e.Label == "iftar" {
				em.Color = Night
				em.Description += "\n" + lang.T("bot.iftar_note")
			}
		}
	case schedule.KindPre:
		title := prayerTitle(lang, e.Label, e.Prayer)
		em.Title = "⏳ " + title
		em.Description = lang.T("bot.prayer_soon", title, e.Lead, lang.Time(e.Time.In(e.Location), h24), e.Place) + fmt.Sprintf(" (<t:%d:R>)", e.Time.Unix())
	case schedule.KindSuhoor:
		em.Title = "🌙 " + lang.Prayer("suhoor")
		em.Color = Night
		stop := lang.Time(e.Time.In(e.Location), h24)
		if e.Imsak.OK && e.Fajr.OK && !e.Imsak.At.Equal(e.Fajr.At) {
			em.Description = lang.T("bot.suhoor_imsak", e.Lead, stop, lang.Time(e.Fajr.At.In(e.Location), h24), e.Place)
		} else {
			em.Description = lang.T("bot.suhoor_fajr", e.Lead, stop, e.Place)
		}
		em.Description += fmt.Sprintf(" (<t:%d:R>)", e.Time.Unix())
	case schedule.KindKahf:
		em.Title = "📖 " + lang.T("bot.kahf_title")
		em.Color = Night
		em.Description = lang.T("bot.kahf_text", quran.ReaderURL(quran.Ref{Surah: 18, From: 1, To: 1}, quran.TranslationFor(e.Guild.Translation, langCode(e.Guild))))
		em.Footer = &discordgo.MessageEmbedFooter{Text: "globalquran.com", IconURL: IconURL}
	case schedule.KindVerse:
		return s.renderVerse(ctx, e, lang)
	default:
		return nil
	}
	msg := &discordgo.MessageSend{Embeds: []*discordgo.MessageEmbed{em}, AllowedMentions: &discordgo.MessageAllowedMentions{}}
	if e.UserID != "" {
		s.addAdhan(msg, e, lang)
		em.Footer.Text += " · /remindme off"
	}
	if e.RoleID != "" && e.Kind != schedule.KindKahf {
		msg.Content = "<@&" + e.RoleID + ">"
		msg.AllowedMentions = &discordgo.MessageAllowedMentions{Roles: []string{e.RoleID}}
	}
	return msg
}

func (s *Sender) renderVerse(ctx context.Context, e schedule.Event, lang *i18n.Lang) *discordgo.MessageSend {
	b := s.Bot
	surahs, err := b.Quran.Surahs(ctx)
	if err != nil {
		b.log().Warn("daily verse: surah list", "err", err)
		return nil
	}
	date := e.At.In(e.Location)
	ref := quran.DailyRef(date, surahs)
	tr := quran.TranslationFor(firstNonEmpty(e.Translation, e.Guild.Translation), langCode(e.Guild))
	em, err := b.passageEmbed(ctx, lang, surahs, ref, tr, true)
	if err != nil {
		b.log().Warn("daily verse", "ref", ref.String(), "err", err)
		return nil
	}
	em.Author = &discordgo.MessageEmbedAuthor{Name: "📖 " + lang.T("bot.verse_of_day") + " · " + lang.Date(date)}
	return &discordgo.MessageSend{Embeds: []*discordgo.MessageEmbed{em}, AllowedMentions: &discordgo.MessageAllowedMentions{},
		Components: []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{
			discordgo.Button{Label: "globalquran.com", Style: discordgo.LinkButton, URL: quran.ReaderURL(ref, tr)}}}}}
}

// addAdhan attaches the adhan to a member's prayer reminder (never to sunrise, Suhoor or a notice before),
// with a button to the full recording on muslimsalat.com.
func (s *Sender) addAdhan(msg *discordgo.MessageSend, e schedule.Event, lang *i18n.Lang) {
	if e.Kind != schedule.KindPrayer || e.Prayer == prayer.Sunrise || e.Adhan == "off" || s.Bot.Adhan == nil {
		return
	}
	rec := s.Bot.Adhan.For(e.Prayer)
	if rec == nil {
		return
	}
	data, name := rec.Clip, "adhan.mp3"
	if e.Adhan == "full" {
		data = rec.Full
	}
	if strings.Contains(rec.URL, "fajr") {
		name = "adhan-fajr.mp3"
	}
	msg.Files = []*discordgo.File{{Name: name, ContentType: "audio/mpeg", Reader: bytes.NewReader(data)}}
	msg.Components = []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{
		discordgo.Button{Label: lang.T("bot.full_adhan"), Style: discordgo.LinkButton, URL: rec.URL},
	}}}
}
