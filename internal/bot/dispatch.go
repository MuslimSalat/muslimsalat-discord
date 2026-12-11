package bot

import (
	"context"
	"sort"
	"strings"

	"github.com/bwmarrin/discordgo"

	"github.com/MuslimSalat/muslimsalat-discord/internal/i18n"
)

// isEphemeral says, before the work is done, whether the answer is private (it must be decided when deferring).
func (b *Bot) isEphemeral(in *discordgo.Interaction) bool {
	if in.Type != discordgo.InteractionApplicationCommand {
		return false
	}
	switch in.ApplicationCommandData().Name {
	case "settings", "myplace", "help", "remindme":
		return true
	}
	return false
}

// Dispatch runs one command or button.
func (b *Bot) Dispatch(ctx context.Context, in *discordgo.Interaction) *Reply {
	r, err := b.newReq(in)
	if err != nil {
		return errorReply(err)
	}
	var rep *Reply
	if in.Type == discordgo.InteractionMessageComponent {
		rep, err = b.button(ctx, in, r.lang)
	} else {
		switch r.name {
		case "prayertimes":
			rep, err = b.cmdPrayerTimes(ctx, r)
		case "nextprayer":
			rep, err = b.cmdNextPrayer(ctx, r)
		case "qibla":
			rep, err = b.cmdQibla(ctx, r)
		case "ramadan":
			rep, err = b.cmdRamadan(ctx, r)
		case "hijri":
			rep, err = b.cmdHijri(ctx, r)
		case "quran":
			rep, err = b.cmdQuran(ctx, r)
		case "tafsir":
			rep, err = b.cmdTafsir(ctx, r)
		case "recite":
			rep, err = b.cmdRecite(ctx, r)
		case "myplace":
			rep, err = b.cmdMyPlace(ctx, r)
		case "remindme":
			rep, err = b.cmdRemindMe(ctx, r)
		case "help":
			rep = b.cmdHelp(r)
		case "settings":
			rep, err = b.cmdSettings(ctx, r)
		default:
			rep = &Reply{Content: "Unknown command.", Ephemeral: true}
		}
	}
	if err != nil {
		if _, user := err.(*userError); !user {
			b.log().Warn("command failed", "command", r.name, "sub", r.sub, "guild", in.GuildID, "err", err)
		}
		rep = errorReply(err)
		if b.isEphemeral(in) {
			rep.Ephemeral = true
		}
	}
	return rep
}

func (b *Bot) cmdHelp(r *req) *Reply {
	lang := r.lang
	e := &discordgo.MessageEmbed{
		Title: AdhanIcon + " MuslimSalat", URL: SiteURL, Color: Gold, Description: lang.T("bot.help_intro"),
		Thumbnail: &discordgo.MessageEmbedThumbnail{URL: IconURL},
		Fields: []*discordgo.MessageEmbedField{
			{Name: lang.T("bot.help_times"), Value: lang.T("bot.help_times_list")},
			{Name: lang.T("bot.help_quran"), Value: lang.T("bot.help_quran_list")},
			{Name: lang.T("bot.help_setup"), Value: lang.T("bot.help_setup_list")},
		},
		Footer: &discordgo.MessageEmbedFooter{Text: lang.T("bot.help_footer"), IconURL: IconURL},
	}
	var buttons []discordgo.MessageComponent
	if b.InviteURL != "" {
		buttons = append(buttons, discordgo.Button{Label: lang.T("bot.add_to_server"), Style: discordgo.LinkButton, URL: b.InviteURL})
	}
	buttons = append(buttons, discordgo.Button{Label: "muslimsalat.com", Style: discordgo.LinkButton, URL: SiteURL})
	if b.SupportURL != "" {
		buttons = append(buttons, discordgo.Button{Label: lang.T("bot.support"), Style: discordgo.LinkButton, URL: b.SupportURL})
	}
	return &Reply{Embeds: []*discordgo.MessageEmbed{e}, Components: []discordgo.MessageComponent{discordgo.ActionsRow{Components: buttons}}, Ephemeral: true}
}

// Autocomplete suggests methods, translations, reciters and languages as the member types.
func (b *Bot) Autocomplete(ctx context.Context, in *discordgo.Interaction) []*discordgo.ApplicationCommandOptionChoice {
	r, err := b.newReq(in)
	if err != nil {
		return nil
	}
	f, ok := r.focused()
	if !ok {
		return nil
	}
	typed, _ := f.Value.(string)
	q := strings.ToLower(strings.TrimSpace(typed))
	var out []*discordgo.ApplicationCommandOptionChoice
	add := func(name, value string) bool {
		if len([]rune(name)) > 100 {
			name = string([]rune(name)[:97]) + "…"
		}
		out = append(out, &discordgo.ApplicationCommandOptionChoice{Name: name, Value: value})
		return len(out) < 25
	}
	match := func(s ...string) bool {
		if q == "" {
			return true
		}
		for _, v := range s {
			if strings.Contains(strings.ToLower(v), q) {
				return true
			}
		}
		return false
	}
	switch f.Name {
	case "method":
		add("Local mosque's timetable (recommended)", "local")
		ms, err := b.Times.Methods(ctx)
		if err != nil {
			return out
		}
		for _, m := range ms {
			if match(m.ID, m.Name) && !add(m.Name, m.ID) {
				break
			}
		}
	case "translation":
		eds, err := b.Quran.Editions(ctx)
		if err != nil {
			return nil
		}
		// the member's language first
		mine := r.lang.Code
		if mine == "ckb" {
			mine = "ku"
		}
		sort.SliceStable(eds, func(i, j int) bool { return eds[i].Language == mine && eds[j].Language != mine })
		for _, e := range eds {
			if e.Type != "translation" {
				continue
			}
			if match(e.ID, e.Name, e.EnglishName, e.Language, languageName(e.Language)) && !add(e.Label()+" · "+e.ID, e.ID) {
				break
			}
		}
	case "reciter":
		recs, err := b.Quran.Reciters(ctx)
		if err != nil {
			return nil
		}
		sort.SliceStable(recs, func(i, j int) bool { return recs[i].ID == DefaultReciter && recs[j].ID != DefaultReciter })
		for _, rc := range recs {
			if match(rc.ID, rc.Name) && !add(rc.Name+" · "+rc.ID, rc.ID) {
				break
			}
		}
	case "language":
		add("Each member's own Discord language", "auto")
		for _, l := range i18n.All() {
			if match(l.Code, l.Name, l.English) && !add(l.Name+" · "+l.English, l.Code) {
				break
			}
		}
	}
	return out
}

// languageName is the English name of a language code, for searching translations by "urdu" or "turkish".
func languageName(code string) string {
	if code == "ku" {
		code = "ckb"
	}
	if code == "tl" {
		code = "fil"
	}
	if i18n.Known(code) {
		return i18n.Get(code).English
	}
	return ""
}
