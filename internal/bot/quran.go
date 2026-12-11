package bot

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"

	"github.com/MuslimSalat/muslimsalat-discord/internal/i18n"
	"github.com/MuslimSalat/muslimsalat-discord/internal/quran"
)

// ArabicEdition is the Arabic text shown with translations (it renders cleanly in Discord's fonts).
const ArabicEdition = "quran-simple"

// DefaultReciter is Mishary Rashid Alafasy (verse-by-verse and whole surahs).
const DefaultReciter = "ar.alafasy"

func (b *Bot) translationFor(r *req) string {
	if t := r.str("translation"); t != "" {
		return t
	}
	return quran.TranslationFor(r.guild.Translation, r.lang.Code)
}

func (b *Bot) cmdQuran(ctx context.Context, r *req) (*Reply, error) {
	surahs, err := b.Quran.Surahs(ctx)
	if err != nil {
		return nil, err
	}
	ref, err := quran.ParseRef(r.str("reference"), surahs)
	if err != nil {
		return nil, uerr("%s", err.Error())
	}
	return b.passageReply(ctx, r.lang, surahs, ref, b.translationFor(r), r.boolean("arabic", true))
}

// passageReply is the embed for a passage with Previous / Next buttons.
func (b *Bot) passageReply(ctx context.Context, lang *i18n.Lang, surahs []quran.Surah, ref quran.Ref, tr string, arabic bool) (*Reply, error) {
	e, err := b.passageEmbed(ctx, lang, surahs, ref, tr, arabic)
	if err != nil {
		return nil, err
	}
	return &Reply{Embeds: []*discordgo.MessageEmbed{e}, Components: navButtons(surahs, ref, tr, arabic)}, nil
}

func (b *Bot) passageEmbed(ctx context.Context, lang *i18n.Lang, surahs []quran.Surah, ref quran.Ref, tr string, arabic bool) (*discordgo.MessageEmbed, error) {
	eds := []string{tr}
	if arabic && tr != ArabicEdition {
		eds = []string{ArabicEdition, tr}
	}
	ayahs, err := b.Quran.Passage(ctx, ref, eds)
	if err != nil {
		return nil, err
	}
	ed, _ := b.Quran.Edition(ctx, tr)
	s := surahs[ref.Surah-1]
	var sb strings.Builder
	for i, a := range ayahs {
		if i > 0 {
			sb.WriteString("\n\n")
		}
		if arabic {
			if t := a.Text[ArabicEdition]; t != "" {
				sb.WriteString(rtl(t+" ﴿"+arabicDigits(a.Number)+"﴾") + "\n")
			}
		}
		if t := a.Text[tr]; t != "" && tr != ArabicEdition {
			if quran.IsRTL(tr) {
				fmt.Fprintf(&sb, "%s", rtl(fmt.Sprintf("%s ﴿%d﴾", t, a.Number)))
			} else {
				fmt.Fprintf(&sb, "%s", ltr(fmt.Sprintf("**%d.** %s", a.Number, t)))
			}
		}
	}
	link := quran.ReaderURL(ref, tr)
	return &discordgo.MessageEmbed{
		Title:       fmt.Sprintf("%s %s · %s", s.NameEnglish, ref, s.NameArabic),
		URL:         link,
		Color:       Night,
		Description: clip(lrm+sb.String(), 4000, link),
		Footer:      &discordgo.MessageEmbedFooter{Text: ed.Label() + " · globalquran.com", IconURL: IconURL},
	}, nil
}

// clip keeps text within Discord's limit, ending with a link to the rest.
func clip(s string, max int, link string) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	more := fmt.Sprintf("… [Read on](%s)", link)
	r := []rune(s)
	cut := max - utf8.RuneCountInString(more)
	// end at a space when there is one nearby
	for i := cut; i > cut-200 && i > 0; i-- {
		if r[i] == ' ' || r[i] == '\n' {
			cut = i
			break
		}
	}
	return strings.TrimSpace(string(r[:cut])) + more
}

// Discord gives a block of lines one direction, taken from its first letter, so an English line under an
// Arabic one was laid out right to left ("[All] praise" came out as "] .2All["). Each line is wrapped in a
// Unicode directional isolate, and the block starts left to right.
const (
	lrm = "\u200e"
	lri = "\u2066"
	rli = "\u2067"
	pdi = "\u2069"
)

func rtl(s string) string { return rli + s + pdi }
func ltr(s string) string { return lri + s + pdi }

var easternDigits = []rune("٠١٢٣٤٥٦٧٨٩")

func arabicDigits(n int) string {
	var sb strings.Builder
	for _, c := range strconv.Itoa(n) {
		sb.WriteRune(easternDigits[c-'0'])
	}
	return sb.String()
}

// navButtons move to the passage before or after, of the same length. The state is in the button id.
func navButtons(surahs []quran.Surah, ref quran.Ref, tr string, arabic bool) []discordgo.MessageComponent {
	a := "1"
	if !arabic {
		a = "0"
	}
	id := func(dir string) string {
		return fmt.Sprintf("q|%d|%d|%d|%s|%s|%s", ref.Surah, ref.From, ref.To, tr, a, dir)
	}
	first := ref.Surah == 1 && ref.From == 1
	last := ref.Surah == 114 && ref.To >= surahs[113].Ayahs
	return []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{
		discordgo.Button{Label: "◀", Style: discordgo.SecondaryButton, CustomID: id("p"), Disabled: first},
		discordgo.Button{Label: "▶", Style: discordgo.SecondaryButton, CustomID: id("n"), Disabled: last},
		discordgo.Button{Label: "globalquran.com", Style: discordgo.LinkButton, URL: quran.ReaderURL(ref, tr)},
	}}}
}

// step moves a passage forward or back by its own length, across surahs.
func step(surahs []quran.Surah, ref quran.Ref, forward bool) quran.Ref {
	n := ref.To - ref.From + 1
	if forward {
		s, from := ref.Surah, ref.To+1
		if from > surahs[s-1].Ayahs {
			if s == 114 {
				return ref
			}
			s, from = s+1, 1
		}
		to := from + n - 1
		if to > surahs[s-1].Ayahs {
			to = surahs[s-1].Ayahs
		}
		return quran.Ref{Surah: s, From: from, To: to}
	}
	s, to := ref.Surah, ref.From-1
	if to < 1 {
		if s == 1 {
			return ref
		}
		s, to = s-1, surahs[s-2].Ayahs
	}
	from := to - n + 1
	if from < 1 {
		from = 1
	}
	return quran.Ref{Surah: s, From: from, To: to}
}

// button handles Previous / Next.
func (b *Bot) button(ctx context.Context, in *discordgo.Interaction, lang *i18n.Lang) (*Reply, error) {
	d := in.MessageComponentData()
	p := strings.Split(d.CustomID, "|")
	if len(p) != 7 || p[0] != "q" {
		return nil, uerr("This button no longer works.")
	}
	su, _ := strconv.Atoi(p[1])
	from, _ := strconv.Atoi(p[2])
	to, _ := strconv.Atoi(p[3])
	surahs, err := b.Quran.Surahs(ctx)
	if err != nil {
		return nil, err
	}
	ref, err := quran.ParseRef(fmt.Sprintf("%d:%d-%d", su, from, to), surahs)
	if err != nil {
		return nil, uerr("%s", err.Error())
	}
	ref = step(surahs, ref, p[6] == "n")
	rep, err := b.passageReply(ctx, lang, surahs, ref, p[4], p[5] == "1")
	if err != nil {
		return nil, err
	}
	rep.Update = true
	return rep, nil
}

func (b *Bot) cmdTafsir(ctx context.Context, r *req) (*Reply, error) {
	surahs, err := b.Quran.Surahs(ctx)
	if err != nil {
		return nil, err
	}
	ref, err := quran.ParseRef(r.str("reference"), surahs)
	if err != nil {
		return nil, uerr("%s", err.Error())
	}
	ref.To = ref.From // one ayah: a tafsir is long
	tid := r.str("tafsir")
	name := ""
	for _, t := range quran.Tafsirs {
		if t.ID == tid || tid == "" {
			tid, name = t.ID, t.Name
			break
		}
	}
	if name == "" {
		return nil, uerr("Pick a tafsir from the list.")
	}
	ayahs, err := b.Quran.Passage(ctx, ref, []string{ArabicEdition, tid})
	if err != nil {
		return nil, err
	}
	a := ayahs[0]
	s := surahs[ref.Surah-1]
	link := quran.ReaderURL(ref, tid)
	text := rtl(a.Text[ArabicEdition]+" ﴿"+arabicDigits(a.Number)+"﴾") + "\n\n" + rtl(a.Text[tid])
	e := &discordgo.MessageEmbed{
		Title: fmt.Sprintf("%s %s — %s · %s", s.NameEnglish, ref, r.lang.T("bot.tafsir"), s.NameArabic), URL: link, Color: Night,
		Description: clip(text, 4000, link),
		Footer:      &discordgo.MessageEmbedFooter{Text: name + " · globalquran.com", IconURL: IconURL},
	}
	return &Reply{Embeds: []*discordgo.MessageEmbed{e}, Components: []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{
		discordgo.Button{Label: "globalquran.com", Style: discordgo.LinkButton, URL: link}}}}}, nil
}

// MaxRecite is how many ayah files one /recite attaches.
const MaxRecite = 5

// cmdRecite attaches the recitation as audio files, which Discord plays in the chat on every device. Playing
// in voice channels is not offered: since March 2026 Discord voice requires the DAVE end-to-end encryption
// protocol, which no maintained Go library implements yet (see the README).
func (b *Bot) cmdRecite(ctx context.Context, r *req) (*Reply, error) {
	surahs, err := b.Quran.Surahs(ctx)
	if err != nil {
		return nil, err
	}
	reciters, err := b.Quran.Reciters(ctx)
	if err != nil {
		return nil, err
	}
	rid := r.str("reciter")
	if rid == "" {
		rid = DefaultReciter
	}
	var rec *quran.Reciter
	for i := range reciters {
		if reciters[i].ID == rid {
			rec = &reciters[i]
		}
	}
	if rec == nil {
		return nil, uerr("Pick a reciter from the list.")
	}
	refText := r.str("reference")
	if n, err := strconv.Atoi(strings.TrimSpace(refText)); err == nil { // a whole surah
		if n < 1 || n > 114 {
			return nil, uerr("There are 114 surahs.")
		}
		s := surahs[n-1]
		u, err := quran.AudioURL(*rec, s, 0)
		if err != nil {
			return nil, uerr("%s", err.Error())
		}
		e := &discordgo.MessageEmbed{Title: fmt.Sprintf("🔊 %d. %s · %s", n, s.NameEnglish, s.NameArabic), URL: u, Color: Night,
			Description: r.lang.T("bot.recite_surah", rec.Name, u),
			Footer:      &discordgo.MessageEmbedFooter{Text: rec.ID + " · globalquran.com", IconURL: IconURL}}
		return &Reply{Embeds: []*discordgo.MessageEmbed{e}, Components: []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{
			discordgo.Button{Label: r.lang.T("bot.listen"), Style: discordgo.LinkButton, URL: u},
			discordgo.Button{Label: "globalquran.com", Style: discordgo.LinkButton, URL: quran.ReaderURL(quran.Ref{Surah: n, From: 1, To: 1}, "")},
		}}}}, nil
	}
	ref, err := quran.ParseRef(refText, surahs)
	if err != nil {
		return nil, uerr("%s", err.Error())
	}
	if ref.To-ref.From+1 > MaxRecite {
		ref.To = ref.From + MaxRecite - 1
	}
	s := surahs[ref.Surah-1]
	max := b.MaxUpload
	if max == 0 {
		max = 10 << 20
	}
	var files []*discordgo.File
	var total int64
	for a := ref.From; a <= ref.To; a++ {
		u, err := quran.AudioURL(*rec, s, a)
		if err != nil {
			return nil, uerr("%s", err.Error())
		}
		data, err := b.Quran.Download(ctx, u, max-total)
		if err != nil {
			if len(files) > 0 {
				break // attach what fits
			}
			return nil, err
		}
		total += int64(len(data))
		files = append(files, &discordgo.File{Name: fmt.Sprintf("%03d-%03d-%s.mp3", ref.Surah, a, strings.TrimPrefix(rec.ID, "ar.")),
			ContentType: "audio/mpeg", Reader: bytes.NewReader(data)})
	}
	shown := quran.Ref{Surah: ref.Surah, From: ref.From, To: ref.From + len(files) - 1}
	e := &discordgo.MessageEmbed{Title: fmt.Sprintf("🔊 %s %s · %s", s.NameEnglish, shown, s.NameArabic), URL: quran.ReaderURL(shown, ""),
		Color: Night, Description: r.lang.T("bot.recite_by", rec.Name),
		Footer: &discordgo.MessageEmbedFooter{Text: rec.ID + " · globalquran.com", IconURL: IconURL}}
	return &Reply{Embeds: []*discordgo.MessageEmbed{e}, Files: files}, nil
}
