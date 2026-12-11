package bot

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/MuslimSalat/muslimsalat-discord/internal/i18n"
	"github.com/MuslimSalat/muslimsalat-discord/internal/prayer"
	"github.com/MuslimSalat/muslimsalat-discord/internal/schedule"
)

// placeURL links to the place's page on muslimsalat.com.
func placeURL(k prayer.Key) string {
	return SiteURL + "/" + prayer.PathPlace(strings.ToLower(k.Place))
}

func footer(t *prayer.Times, lang *i18n.Lang) *discordgo.MessageEmbedFooter {
	return &discordgo.MessageEmbedFooter{Text: lang.T("bot.times_by", t.Info.MethodName) + " · muslimsalat.com", IconURL: IconURL}
}

// label is the name a prayer is shown under on a date: Jumuah on Friday, Iftar at Maghrib in Ramadan.
func label(p string, d prayer.Day, ramadan bool) string {
	switch {
	case p == prayer.Dhuhr && d.Date.Weekday() == time.Friday:
		return "jumuah"
	case p == prayer.Maghrib && ramadan:
		return "iftar"
	}
	return p
}

func prayerTitle(lang *i18n.Lang, lbl, p string) string {
	if lbl == "iftar" {
		return lang.Prayer("iftar") + " — " + lang.Prayer(prayer.Maghrib)
	}
	return lang.Prayer(lbl)
}

// HumanDuration: "27 min", "1 h 05 min".
func HumanDuration(d time.Duration) string {
	mins := int(math.Ceil(d.Minutes()))
	if mins < 1 {
		return "<1 min"
	}
	if mins < 60 {
		return fmt.Sprintf("%d min", mins)
	}
	return fmt.Sprintf("%d h %02d min", mins/60, mins%60)
}

type nextInfo struct {
	name, label string
	at          time.Time
	day         prayer.Day
}

// nextPrayer finds the first of the five prayers after now (sunrise is not a prayer).
func nextPrayer(days []prayer.Day, now time.Time, hijri func(i int) prayer.Hijri) (nextInfo, bool) {
	for i, d := range days {
		for _, p := range prayer.Order {
			if p == prayer.Sunrise {
				continue
			}
			if c := d.Get(p); c.OK && c.At.After(now) {
				return nextInfo{name: p, label: label(p, d, hijri(i).IsRamadan()), at: c.At, day: d}, true
			}
		}
	}
	return nextInfo{}, false
}

func (b *Bot) hijriFn(days []prayer.Day, adj int) func(i int) prayer.Hijri {
	return func(i int) prayer.Hijri { return schedule.AdjustedHijri(days, i, adj) }
}

// parseDay reads "", "today", "tomorrow", a weekday or YYYY-MM-DD, relative to today at the place.
func parseDay(s string, today time.Time) (time.Time, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "", "today":
		return today, nil
	case "tomorrow":
		return today.AddDate(0, 0, 1), nil
	case "yesterday":
		return today.AddDate(0, 0, -1), nil
	}
	for i := 0; i < 7; i++ {
		wd := time.Weekday(i)
		if s == strings.ToLower(wd.String()) || s == strings.ToLower(wd.String()[:3]) {
			diff := (i - int(today.Weekday()) + 7) % 7
			return today.AddDate(0, 0, diff), nil
		}
	}
	d, err := prayer.ParseDate(s)
	if err != nil {
		return time.Time{}, uerr("Write the date as YYYY-MM-DD (for example 2027-02-08), or \"tomorrow\", or a weekday.")
	}
	if d.Year() < 1900 || d.Year() > 2200 {
		return time.Time{}, uerr("That date is out of range.")
	}
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, today.Location()), nil
}

func (b *Bot) cmdPrayerTimes(ctx context.Context, r *req) (*Reply, error) {
	k, own, err := b.placeFor(r)
	if err != nil {
		return nil, err
	}
	now := b.now()
	w, err := b.Times.Window(ctx, k, now.Add(-48*time.Hour), now.Add(72*time.Hour))
	if err != nil {
		return nil, err
	}
	ln := now.In(w.Loc)
	today := time.Date(ln.Year(), ln.Month(), ln.Day(), 0, 0, 0, 0, w.Loc)
	date, err := parseDay(r.str("date"), today)
	if err != nil {
		return nil, err
	}
	adj := 0
	if own {
		adj = r.guild.HijriAdjust
	}
	days, idx := w.Days, -1
	for i, d := range days {
		if d.Date.Equal(date) {
			idx = i
		}
	}
	if idx < 0 { // another month: fetch that day (Hijri adjustment then uses the day itself)
		t, d, err := b.Times.Day(ctx, k, date)
		if err != nil {
			return nil, err
		}
		w, days, idx = t, []prayer.Day{d}, 0
	}
	return &Reply{Embeds: []*discordgo.MessageEmbed{b.dayEmbed(r.lang, r.guild.Clock24, k, w, days, idx, adj, now)}}, nil
}

// dayEmbed is one day's six times, the next prayer marked.
func (b *Bot) dayEmbed(lang *i18n.Lang, h24 bool, k prayer.Key, t *prayer.Times, days []prayer.Day, idx, adj int, now time.Time) *discordgo.MessageEmbed {
	d := days[idx]
	h := schedule.AdjustedHijri(days, idx, adj)
	next, hasNext := nextPrayer(days, now, b.hijriFn(days, adj))
	desc := lang.LongDate(d.Date)
	if h.OK() {
		desc += " · " + lang.Hijri(h.Day, h.Month, h.Year)
	}
	if h.IsRamadan() {
		desc += " · 🌙 " + lang.T("bot.ramadan_day", h.Day)
	}
	e := &discordgo.MessageEmbed{
		Title: lang.T("today.title", t.Info.Name), URL: placeURL(k), Color: Gold, Description: desc,
		Thumbnail: &discordgo.MessageEmbedThumbnail{URL: IconURL}, Footer: footer(t, lang),
	}
	for _, p := range prayer.Order {
		c := d.Get(p)
		val := "—"
		if c.OK {
			val = "**" + lang.Time(c.At, h24) + "**"
			if hasNext && next.name == p && next.day.Date.Equal(d.Date) {
				val = "▸ " + val + "\n" + fmt.Sprintf("<t:%d:R>", c.At.Unix())
			}
		}
		e.Fields = append(e.Fields, &discordgo.MessageEmbedField{Name: prayerTitle(lang, label(p, d, h.IsRamadan()), p), Value: val, Inline: true})
	}
	if h.IsRamadan() && d.Imsak.OK {
		e.Fields = append(e.Fields, &discordgo.MessageEmbedField{Name: lang.T("ram.suhoorends"),
			Value: lang.T("bot.imsak_line", lang.Time(d.Imsak.At, h24), lang.Time(d.Fajr.At, h24))})
	}
	if t.Info.Timezone != "" {
		e.Fields = append(e.Fields, &discordgo.MessageEmbedField{Name: lang.T("bot.local_time"), Value: t.Info.Timezone + " · " + lang.Time(now.In(t.Loc), h24)})
	}
	return e
}

func (b *Bot) cmdNextPrayer(ctx context.Context, r *req) (*Reply, error) {
	k, own, err := b.placeFor(r)
	if err != nil {
		return nil, err
	}
	now := b.now()
	w, err := b.Times.Window(ctx, k, now.Add(-48*time.Hour), now.Add(72*time.Hour))
	if err != nil {
		return nil, err
	}
	adj := 0
	if own {
		adj = r.guild.HijriAdjust
	}
	n, ok := nextPrayer(w.Days, now, b.hijriFn(w.Days, adj))
	if !ok {
		return nil, uerr("No upcoming prayer time was found for %s.", w.Info.Name)
	}
	lang, h24 := r.lang, r.guild.Clock24
	e := &discordgo.MessageEmbed{
		Title: AdhanIcon + " " + lang.T("today.next") + ": " + prayerTitle(lang, n.label, n.name), URL: placeURL(k), Color: Gold,
		Description: fmt.Sprintf("**%s** · %s (<t:%d:R>)\n%s", lang.Time(n.at, h24), HumanDuration(n.at.Sub(now)), n.at.Unix(), w.Info.Name),
		Footer:      footer(w, lang),
	}
	return &Reply{Embeds: []*discordgo.MessageEmbed{e}}, nil
}

func (b *Bot) cmdQibla(ctx context.Context, r *req) (*Reply, error) {
	k, _, err := b.placeFor(r)
	if err != nil {
		return nil, err
	}
	now := b.now()
	w, err := b.Times.Window(ctx, k, now, now)
	if err != nil {
		return nil, err
	}
	deg := w.Info.Qibla
	km := prayer.KaabaDistanceKm(w.Info.Latitude, w.Info.Longitude)
	lang := r.lang
	e := &discordgo.MessageEmbed{
		Title: "🧭 " + lang.T("qib.title", w.Info.Name), URL: placeURL(k), Color: Gold,
		Description: fmt.Sprintf("**%.1f°** %s (%s)\n%s", deg, lang.T("bot.from_north"), prayer.CompassPoint(deg),
			lang.T("bot.qibla_how", fmt.Sprintf("%.0f", deg))),
		Fields: []*discordgo.MessageEmbedField{{Name: lang.T("bot.distance"), Value: fmt.Sprintf("%s km", commas(int(km+0.5))), Inline: true}},
		Image:  &discordgo.MessageEmbedImage{URL: fmt.Sprintf("%s/qibla_compass/400/%.2f.png?style=astrolabe", SiteURL, deg)},
		Footer: &discordgo.MessageEmbedFooter{Text: "muslimsalat.com", IconURL: IconURL},
	}
	return &Reply{Embeds: []*discordgo.MessageEmbed{e}}, nil
}

func commas(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func (b *Bot) cmdRamadan(ctx context.Context, r *req) (*Reply, error) {
	k, own, err := b.placeFor(r)
	if err != nil {
		return nil, err
	}
	now := b.now()
	adj := 0
	if own {
		adj = r.guild.HijriAdjust
	}
	lang, h24 := r.lang, r.guild.Clock24
	// are we in Ramadan now? (the cached month, with the server's adjustment)
	w, err := b.Times.Window(ctx, k, now.Add(-72*time.Hour), now.Add(72*time.Hour))
	if err != nil {
		return nil, err
	}
	ln := now.In(w.Loc)
	today := time.Date(ln.Year(), ln.Month(), ln.Day(), 0, 0, 0, 0, w.Loc)
	e := &discordgo.MessageEmbed{Color: Night, URL: placeURL(k), Footer: footer(w, lang), Thumbnail: &discordgo.MessageEmbedThumbnail{URL: IconURL}}
	for i, d := range w.Days {
		if !d.Date.Equal(today) {
			continue
		}
		h := schedule.AdjustedHijri(w.Days, i, adj)
		if !h.IsRamadan() {
			break
		}
		e.Title = "🌙 " + lang.T("ram.title", h.Year, w.Info.Name)
		e.Description = lang.T("bot.ramadan_day", h.Day)
		e.Fields = append(e.Fields,
			&discordgo.MessageEmbedField{Name: lang.T("ram.suhoorends"), Value: suhoorText(lang, d, h24), Inline: true},
			&discordgo.MessageEmbedField{Name: lang.T("ram.iftartoday"), Value: "**" + lang.Time(d.Maghrib.At, h24) + "**" + rel(d.Maghrib, now), Inline: true})
		if i+1 < len(w.Days) {
			t := w.Days[i+1]
			if th := schedule.AdjustedHijri(w.Days, i+1, adj); th.IsRamadan() {
				e.Fields = append(e.Fields, &discordgo.MessageEmbedField{Name: lang.T("bot.tomorrow"),
					Value: lang.T("bot.suhoor_iftar_line", lang.Time(stopAt(t), h24), lang.Time(t.Maghrib.At, h24))})
			}
		}
		e.Fields = append(e.Fields, &discordgo.MessageEmbedField{Name: "\u200b", Value: lang.T("bot.moon_note")})
		return &Reply{Embeds: []*discordgo.MessageEmbed{e}}, nil
	}
	// not Ramadan: the coming one, from ramadan.json
	rt, err := b.Times.Ramadan(ctx, k)
	if err != nil {
		return nil, err
	}
	var first, last prayer.Day
	for _, d := range rt.Days {
		if d.Date.Before(today) {
			continue
		}
		if first.Date.IsZero() {
			first = d
		}
		last = d
	}
	if first.Date.IsZero() {
		return nil, uerr("The dates of the next Ramadan are not available yet for %s.", rt.Info.Name)
	}
	// the server's adjustment moves the start too
	start := first.Date.AddDate(0, 0, -adj)
	days := int(start.Sub(today).Hours()/24 + 0.5)
	e.Title = "🌙 " + lang.T("ram.title", first.Hijri.Year, rt.Info.Name)
	e.Description = lang.T("bot.ramadan_starts", lang.LongDate(start), days, lang.Date(last.Date.AddDate(0, 0, -adj)))
	e.Fields = append(e.Fields,
		&discordgo.MessageEmbedField{Name: lang.T("bot.first_day"), Value: lang.T("bot.suhoor_iftar_line", lang.Time(stopAt(first), h24), lang.Time(first.Maghrib.At, h24))},
		&discordgo.MessageEmbedField{Name: "\u200b", Value: lang.T("bot.moon_note")})
	e.Footer = footer(rt, lang)
	return &Reply{Embeds: []*discordgo.MessageEmbed{e}}, nil
}

func stopAt(d prayer.Day) time.Time {
	if d.Imsak.OK {
		return d.Imsak.At
	}
	return d.Fajr.At
}

func suhoorText(lang *i18n.Lang, d prayer.Day, h24 bool) string {
	if d.Imsak.OK && d.Fajr.OK && !d.Imsak.At.Equal(d.Fajr.At) {
		return lang.T("bot.imsak_line", lang.Time(d.Imsak.At, h24), lang.Time(d.Fajr.At, h24))
	}
	return "**" + lang.Time(d.Fajr.At, h24) + "** (" + lang.Prayer(prayer.Fajr) + ")"
}

func rel(c prayer.Clock, now time.Time) string {
	if c.OK && c.At.After(now) {
		return fmt.Sprintf(" · <t:%d:R>", c.At.Unix())
	}
	return ""
}

func (b *Bot) cmdHijri(ctx context.Context, r *req) (*Reply, error) {
	k, own, err := b.placeFor(r)
	if err == errNoPlace {
		k, own, err = prayer.Key{Place: "Makkah"}, false, nil // with no place, the date in Makkah (Umm al-Qura)
	}
	if err != nil {
		return nil, err
	}
	now := b.now()
	w, err := b.Times.Window(ctx, k, now.Add(-72*time.Hour), now.Add(72*time.Hour))
	if err != nil {
		return nil, err
	}
	ln := now.In(w.Loc)
	today := time.Date(ln.Year(), ln.Month(), ln.Day(), 0, 0, 0, 0, w.Loc)
	date, err := parseDay(r.str("date"), today)
	if err != nil {
		return nil, err
	}
	adj := 0
	if own {
		adj = r.guild.HijriAdjust
	}
	var h prayer.Hijri
	found := false
	for i, d := range w.Days {
		if d.Date.Equal(date) {
			h, found = schedule.AdjustedHijri(w.Days, i, adj), true
		}
	}
	if !found {
		_, d, err := b.Times.Day(ctx, k, date)
		if err != nil {
			return nil, err
		}
		h = d.Hijri
	}
	if !h.OK() {
		return nil, uerr("No Hijri date is available for that day.")
	}
	lang := r.lang
	desc := fmt.Sprintf("**%s**\n%s", lang.Hijri(h.Day, h.Month, h.Year), lang.LongDate(date))
	if adj != 0 {
		desc += "\n" + lang.T("bot.hijri_adjusted", fmt.Sprintf("%+d", adj))
	}
	e := &discordgo.MessageEmbed{Title: "📅 " + lang.T("table.hijri"), Color: Gold, Description: desc,
		Footer: &discordgo.MessageEmbedFooter{Text: lang.T("bot.hijri_for", w.Info.Name) + " · muslimsalat.com", IconURL: IconURL}}
	return &Reply{Embeds: []*discordgo.MessageEmbed{e}}, nil
}

func (b *Bot) cmdMyPlace(ctx context.Context, r *req) (*Reply, error) {
	if r.userID == "" {
		return nil, uerr("Discord did not say who you are.")
	}
	if r.boolean("forget", false) {
		if err := b.Store.SetUserPlace(r.userID, ""); err != nil {
			return nil, err
		}
		return &Reply{Content: r.lang.T("bot.myplace_forgot"), Ephemeral: true}, nil
	}
	p := r.str("place")
	if p == "" {
		cur, err := b.Store.UserPlace(r.userID)
		if err != nil {
			return nil, err
		}
		if cur == "" {
			return &Reply{Content: r.lang.T("bot.myplace_none"), Ephemeral: true}, nil
		}
		return &Reply{Content: r.lang.T("bot.myplace_is", cur), Ephemeral: true}, nil
	}
	c, err := prayer.CleanPlace(p)
	if err != nil {
		return nil, uerr("%s", err.Error())
	}
	now := b.now()
	w, err := b.Times.Window(ctx, prayer.Key{Place: c}, now, now)
	if err != nil {
		return nil, err
	}
	if err := b.Store.SetUserPlace(r.userID, c); err != nil {
		return nil, err
	}
	return &Reply{Content: r.lang.T("bot.myplace_saved", w.Info.Name, w.Info.Timezone, w.Info.MethodName), Ephemeral: true}, nil
}
