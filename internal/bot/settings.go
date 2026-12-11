package bot

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/MuslimSalat/muslimsalat-discord/internal/i18n"
	"github.com/MuslimSalat/muslimsalat-discord/internal/prayer"
	"github.com/MuslimSalat/muslimsalat-discord/internal/quran"
	"github.com/MuslimSalat/muslimsalat-discord/internal/schedule"
	"github.com/MuslimSalat/muslimsalat-discord/internal/store"
)

// canManage double-checks the Manage Server permission (Discord also hides the command from others).
func canManage(in *discordgo.Interaction) bool {
	return in.Member != nil && in.Member.Permissions&(discordgo.PermissionManageGuild|discordgo.PermissionAdministrator) != 0
}

func (b *Bot) cmdSettings(ctx context.Context, r *req) (*Reply, error) {
	if r.in.GuildID == "" {
		return nil, uerr("Settings are for servers. Use `/myplace` to save your own place.")
	}
	if !canManage(r.in) {
		return nil, uerr("Only members who can manage the server can change its settings.")
	}
	g := r.guild
	g.ID = r.in.GuildID
	switch r.sub {
	case "place":
		k, err := keyFromOptions(r)
		if err != nil {
			return nil, err
		}
		w, err := b.check(ctx, k)
		if err != nil {
			return nil, err
		}
		g.Place, g.Method, g.Asr = k.Place, k.Method, k.Asr
		if err := b.Store.SaveGuild(g); err != nil {
			return nil, err
		}
		msg := r.lang.T("bot.set_place", w.Info.Name, w.Info.Timezone, w.Info.MethodName) + timetableNote(k)
		if rems, _ := b.Store.Reminders(g.ID); len(rems) == 0 {
			msg += "\n\n" + r.lang.T("bot.next_step_reminders")
		}
		return &Reply{Content: msg, Ephemeral: true}, nil

	case "reminders":
		return b.setReminders(ctx, r, g)

	case "stop":
		ok, err := b.Store.DeleteReminder(g.ID, r.id("channel"))
		if err != nil {
			return nil, err
		}
		if !ok {
			return &Reply{Content: r.lang.T("bot.no_reminders_in", "<#"+r.id("channel")+">"), Ephemeral: true}, nil
		}
		return &Reply{Content: r.lang.T("bot.stopped_in", "<#"+r.id("channel")+">"), Ephemeral: true}, nil

	case "daily-verse":
		tr := r.str("translation")
		if tr != "" {
			if err := b.checkTranslation(ctx, tr); err != nil {
				return nil, err
			}
		}
		v := store.Verse{GuildID: g.ID, ChannelID: r.id("channel"), Hour: r.integer("hour", 8), Translation: tr}
		if err := b.Store.PutVerse(v); err != nil {
			return nil, err
		}
		where := "UTC"
		if g.Place != "" {
			if w, err := b.check(ctx, schedule.GuildKey(g)); err == nil {
				where = w.Info.Timezone
			}
		}
		return &Reply{Content: r.lang.T("bot.verse_set", "<#"+v.ChannelID+">", fmt.Sprintf("%02d:00", v.Hour), where,
			quran.TranslationFor(firstNonEmpty(tr, g.Translation), langCode(g))), Ephemeral: true}, nil

	case "daily-verse-off":
		if _, err := b.Store.DeleteVerse(g.ID); err != nil {
			return nil, err
		}
		return &Reply{Content: r.lang.T("bot.verse_off"), Ephemeral: true}, nil

	case "language":
		code := strings.ToLower(r.str("language"))
		if code == "auto" {
			code = ""
		} else if !i18n.Known(code) {
			return nil, uerr("Pick a language from the list.")
		}
		g.Lang = code
		if err := b.Store.SaveGuild(g); err != nil {
			return nil, err
		}
		if code == "" {
			return &Reply{Content: r.lang.T("bot.lang_auto"), Ephemeral: true}, nil
		}
		l := i18n.Get(code)
		return &Reply{Content: l.T("bot.lang_set", l.Name, quran.TranslationFor(g.Translation, code)), Ephemeral: true}, nil

	case "translation":
		tr := r.str("translation")
		if err := b.checkTranslation(ctx, tr); err != nil {
			return nil, err
		}
		g.Translation = tr
		if err := b.Store.SaveGuild(g); err != nil {
			return nil, err
		}
		ed, _ := b.Quran.Edition(ctx, tr)
		return &Reply{Content: r.lang.T("bot.translation_set", ed.Label()), Ephemeral: true}, nil

	case "hijri":
		d := r.integer("days", 0)
		if d < -2 || d > 2 {
			return nil, uerr("Choose between -2 and +2 days.")
		}
		g.HijriAdjust = d
		if err := b.Store.SaveGuild(g); err != nil {
			return nil, err
		}
		return &Reply{Content: r.lang.T("bot.hijri_set", fmt.Sprintf("%+d", d)), Ephemeral: true}, nil

	case "clock":
		g.Clock24 = r.integer("hours", 12) == 24
		if err := b.Store.SaveGuild(g); err != nil {
			return nil, err
		}
		return &Reply{Content: r.lang.T("bot.clock_set", r.lang.Time(time.Date(2000, 1, 1, 17, 30, 0, 0, time.UTC), g.Clock24)), Ephemeral: true}, nil

	case "show":
		return b.showSettings(ctx, r, g)

	case "test":
		return b.testPost(ctx, r, g)
	}
	return nil, uerr("Unknown setting.")
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

func langCode(g store.Guild) string {
	if g.Lang == "" {
		return "en"
	}
	return g.Lang
}

// keyFromOptions reads place, method and Asr. Method and Asr are kept only when an admin picked one.
func keyFromOptions(r *req) (prayer.Key, error) {
	p, err := prayer.CleanPlace(r.str("place"))
	if err != nil {
		return prayer.Key{}, uerr("%s", err.Error())
	}
	m, err := prayer.CleanMethod(r.str("method"))
	if err != nil {
		return prayer.Key{}, uerr("%s: pick one from the list, or leave it empty for the local mosque.", err.Error())
	}
	a, err := prayer.CleanAsr(r.str("asr"))
	if err != nil {
		return prayer.Key{}, uerr("%s", err.Error())
	}
	return prayer.Key{Place: p, Method: m, Asr: a}, nil
}

func timetableNote(k prayer.Key) string {
	var n []string
	if k.Method != "" {
		n = append(n, "A method was chosen, so it replaces the local mosque's timetable.")
	}
	if k.Asr != "" {
		n = append(n, "The Asr choice replaces the timetable's own Asr.")
	}
	if len(n) == 0 {
		return ""
	}
	return "\n-# " + strings.Join(n, " ")
}

// check fetches today's times, to make sure the place is found before saving it.
func (b *Bot) check(ctx context.Context, k prayer.Key) (*prayer.Times, error) {
	now := b.now()
	return b.Times.Window(ctx, k, now, now)
}

func (b *Bot) checkTranslation(ctx context.Context, id string) error {
	eds, err := b.Quran.Editions(ctx)
	if err != nil {
		return err
	}
	for _, e := range eds {
		if e.ID == id && (e.Type == "translation" || e.Type == "tafsir" || e.Type == "quran") {
			return nil
		}
	}
	return uerr("%q is not a translation: pick one from the list.", id)
}

// parsePrayers reads "all", "fajr, maghrib", "five", "fajr isha sunrise".
func parsePrayers(s string) (uint8, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || s == "all" || s == "five" || s == "5" {
		return store.DefaultPrayers, nil
	}
	var bits uint8
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == ';' || r == '/' }) {
		switch w {
		case "zuhr", "zohr", "duhr", "jumuah", "jummah", "jumma":
			w = "dhuhr"
		case "magrib", "maghreb":
			w = "maghrib"
		case "ishaa", "esha":
			w = "isha"
		case "shurooq", "sunrise":
			w = "sunrise"
		case "all", "five":
			bits |= store.DefaultPrayers
			continue
		}
		bit := store.PrayerBit(w)
		if bit == 0 {
			return 0, uerr("%q is not a prayer: use fajr, sunrise, dhuhr, asr, maghrib, isha, or all.", w)
		}
		bits |= bit
	}
	return bits, nil
}

func prayersText(lang *i18n.Lang, bits uint8) string {
	var out []string
	for _, p := range prayer.Order {
		if bits&store.PrayerBit(p) != 0 {
			out = append(out, lang.Prayer(p))
		}
	}
	if len(out) == 0 {
		return "—"
	}
	return strings.Join(out, ", ")
}

func (b *Bot) setReminders(ctx context.Context, r *req, g store.Guild) (*Reply, error) {
	ch := r.id("channel")
	cur, exists, err := b.Store.Reminder(g.ID, ch)
	if err != nil {
		return nil, err
	}
	rem := cur
	if !exists {
		rem = store.Reminder{GuildID: g.ID, ChannelID: ch, Prayers: store.DefaultPrayers, Ramadan: true, Suhoor: 30}
	}
	if r.has("prayers") {
		if rem.Prayers, err = parsePrayers(r.str("prayers")); err != nil {
			return nil, err
		}
	}
	if r.has("role") {
		rem.RoleID = r.id("role")
		if rem.RoleID == g.ID { // @everyone
			rem.RoleID = ""
		}
	}
	rem.PreMinutes = r.integer("before", rem.PreMinutes)
	rem.Ramadan = r.boolean("ramadan", rem.Ramadan)
	rem.Suhoor = r.integer("suhoor", rem.Suhoor)
	rem.Kahf = r.boolean("kahf", rem.Kahf)
	if r.has("place") {
		k, err := keyFromOptions(r)
		if err != nil {
			return nil, err
		}
		rem.Place, rem.Method, rem.Asr = k.Place, k.Method, k.Asr
	} else if r.has("method") || r.has("asr") {
		return nil, uerr("A method or Asr for one channel goes with a `place:` for it. For the whole server use `/settings place`.")
	}
	k := schedule.KeyFor(rem, g)
	if !k.Valid() {
		return nil, uerr("First set the server's place with `/settings place`, or give this channel a `place:`.")
	}
	w, err := b.check(ctx, k)
	if err != nil {
		return nil, err
	}
	if err := b.Store.PutReminder(rem); err != nil {
		return nil, err
	}
	lang := r.lang
	var sb strings.Builder
	sb.WriteString(lang.T("bot.reminders_set", "<#"+ch+">", prayersText(lang, rem.Prayers), w.Info.Name, w.Info.MethodName))
	if rem.RoleID != "" {
		sb.WriteString("\n" + lang.T("bot.reminders_role", "<@&"+rem.RoleID+">"))
	}
	if rem.PreMinutes > 0 {
		sb.WriteString("\n" + lang.T("bot.reminders_before", rem.PreMinutes))
	}
	if rem.Ramadan {
		sb.WriteString("\n" + lang.T("bot.reminders_ramadan", rem.Suhoor))
	}
	if rem.Kahf {
		sb.WriteString("\n" + lang.T("bot.reminders_kahf"))
	}
	now := b.now()
	if t, err := b.Times.Window(ctx, k, now.Add(-24*time.Hour), now.Add(48*time.Hour)); err == nil {
		if n, ok := nextPrayer(t.Days, now, b.hijriFn(t.Days, g.HijriAdjust)); ok {
			sb.WriteString("\n" + lang.T("bot.reminders_next", prayerTitle(lang, n.label, n.name), lang.Time(n.at, g.Clock24), fmt.Sprintf("<t:%d:R>", n.at.Unix())))
		}
	}
	sb.WriteString("\n-# " + lang.T("bot.reminders_tip"))
	return &Reply{Content: sb.String(), Ephemeral: true}, nil
}

func (b *Bot) showSettings(ctx context.Context, r *req, g store.Guild) (*Reply, error) {
	lang := r.lang
	e := &discordgo.MessageEmbed{Title: "⚙️ " + lang.T("bot.settings_title"), Color: Gold, Footer: &discordgo.MessageEmbedFooter{Text: "muslimsalat.com", IconURL: IconURL}}
	place := lang.T("bot.not_set")
	if g.Place != "" {
		place = g.Place
		if w, err := b.check(ctx, schedule.GuildKey(g)); err == nil {
			place = fmt.Sprintf("%s (%s)\n%s", w.Info.Name, w.Info.Timezone, lang.T("bot.times_by", w.Info.MethodName))
		}
	}
	langName := lang.T("bot.lang_each")
	if g.Lang != "" {
		langName = i18n.Get(g.Lang).Name
	}
	clock := "12"
	if g.Clock24 {
		clock = "24"
	}
	e.Fields = []*discordgo.MessageEmbedField{
		{Name: lang.T("bot.place"), Value: place},
		{Name: lang.T("bot.language"), Value: langName, Inline: true},
		{Name: lang.T("bot.translation"), Value: quran.TranslationFor(g.Translation, langCode(g)), Inline: true},
		{Name: lang.T("bot.hijri_adjust"), Value: fmt.Sprintf("%+d", g.HijriAdjust), Inline: true},
		{Name: lang.T("bot.clock"), Value: clock + " h", Inline: true},
	}
	rems, err := b.Store.Reminders(g.ID)
	if err != nil {
		return nil, err
	}
	if len(rems) == 0 {
		e.Fields = append(e.Fields, &discordgo.MessageEmbedField{Name: lang.T("bot.reminders"), Value: lang.T("bot.none_yet")})
	}
	for _, rem := range rems {
		v := prayersText(lang, rem.Prayers)
		if rem.Place != "" {
			v += " · " + rem.Place
		}
		if rem.RoleID != "" {
			v += " · <@&" + rem.RoleID + ">"
		}
		if rem.PreMinutes > 0 {
			v += fmt.Sprintf(" · −%d min", rem.PreMinutes)
		}
		if rem.Ramadan {
			v += " · 🌙"
		}
		if rem.Kahf {
			v += " · al-Kahf"
		}
		e.Fields = append(e.Fields, &discordgo.MessageEmbedField{Name: lang.T("bot.reminders"), Value: "<#" + rem.ChannelID + "> " + v})
	}
	if vs, _ := b.Store.Verses(g.ID); len(vs) > 0 {
		v := vs[0]
		e.Fields = append(e.Fields, &discordgo.MessageEmbedField{Name: lang.T("bot.daily_verse"),
			Value: fmt.Sprintf("<#%s> · %02d:00 · %s", v.ChannelID, v.Hour, quran.TranslationFor(firstNonEmpty(v.Translation, g.Translation), langCode(g)))})
	}
	return &Reply{Embeds: []*discordgo.MessageEmbed{e}, Ephemeral: true}, nil
}

// testPost posts a sample reminder, so an admin sees at once whether the bot may post in the channel.
func (b *Bot) testPost(ctx context.Context, r *req, g store.Guild) (*Reply, error) {
	ch := r.id("channel")
	rem, ok, _ := b.Store.Reminder(g.ID, ch)
	if !ok {
		rem = store.Reminder{GuildID: g.ID, ChannelID: ch}
	}
	k := schedule.KeyFor(rem, g)
	if !k.Valid() {
		return nil, uerr("First set the server's place with `/settings place`.")
	}
	now := b.now()
	t, err := b.Times.Window(ctx, k, now.Add(-24*time.Hour), now.Add(48*time.Hour))
	if err != nil {
		return nil, err
	}
	n, found := nextPrayer(t.Days, now, b.hijriFn(t.Days, g.HijriAdjust))
	if !found {
		return nil, uerr("No upcoming prayer to show.")
	}
	ev := schedule.Event{ID: "test", At: n.at, Time: n.at, Kind: schedule.KindPrayer, GuildID: g.ID, ChannelID: ch,
		Prayer: n.name, Label: n.label, Place: t.Info.Name, Timetable: t.Info.MethodName, Location: t.Loc, Guild: g}
	msg := (&Sender{Bot: b}).Render(ctx, ev)
	msg.Content = "-# " + r.lang.T("bot.test_note") // no role ping for a test
	msg.AllowedMentions = &discordgo.MessageAllowedMentions{}
	if b.Discord == nil {
		return nil, uerr("Posting is not available.")
	}
	if _, err := b.Discord.ChannelMessageSendComplex(ch, msg); err != nil {
		return nil, uerr("I could not post in <#%s>. Check that I can View Channel, Send Messages and Embed Links there. (%v)", ch, err)
	}
	return &Reply{Content: r.lang.T("bot.test_ok", "<#"+ch+">"), Ephemeral: true}, nil
}
