package bot

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/MuslimSalat/muslimsalat-discord/internal/adhan"
	"github.com/MuslimSalat/muslimsalat-discord/internal/fake"
	"github.com/MuslimSalat/muslimsalat-discord/internal/prayer"
	"github.com/MuslimSalat/muslimsalat-discord/internal/schedule"
	"github.com/MuslimSalat/muslimsalat-discord/internal/store"
)

// fakeDiscord records what the bot posts.
type fakeDiscord struct {
	mu    sync.Mutex
	posts map[string][]*discordgo.MessageSend
	edits []*discordgo.WebhookEdit
	err   error
}

func (f *fakeDiscord) ChannelMessageSendComplex(ch string, m *discordgo.MessageSend, _ ...discordgo.RequestOption) (*discordgo.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	if f.posts == nil {
		f.posts = map[string][]*discordgo.MessageSend{}
	}
	f.posts[ch] = append(f.posts[ch], m)
	return &discordgo.Message{}, nil
}

func (f *fakeDiscord) UserChannelCreate(id string, _ ...discordgo.RequestOption) (*discordgo.Channel, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	return &discordgo.Channel{ID: "dm-" + id}, nil
}

func (f *fakeDiscord) InteractionResponseEdit(_ *discordgo.Interaction, e *discordgo.WebhookEdit, _ ...discordgo.RequestOption) (*discordgo.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.edits = append(f.edits, e)
	return &discordgo.Message{}, nil
}

type env struct {
	b   *Bot
	api *fake.API
	dc  *fakeDiscord
	q   *fake.Quran
}

var testNow = time.Date(2027, 5, 10, 14, 0, 0, 0, time.UTC) // a Monday, 15:00 in London

func newEnv(t *testing.T) *env {
	t.Helper()
	db, err := store.Open(t.TempDir() + "/bot.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	api := fake.New()
	now := func() time.Time { return testNow }
	dc := &fakeDiscord{}
	q := &fake.Quran{}
	b := &Bot{Store: db, Times: prayer.NewService(api, db, now), Quran: q, Discord: dc, Now: now,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), InviteURL: InviteURL("123")}
	return &env{b: b, api: api, dc: dc, q: q}
}

// opt builds an option; a "sub" option holds others.
func opt(name string, v any) *discordgo.ApplicationCommandInteractionDataOption {
	o := &discordgo.ApplicationCommandInteractionDataOption{Name: name, Value: v}
	switch v.(type) {
	case string:
		o.Type = discordgo.ApplicationCommandOptionString
	case float64:
		o.Type = discordgo.ApplicationCommandOptionInteger
	case bool:
		o.Type = discordgo.ApplicationCommandOptionBoolean
	}
	return o
}

func subcmd(name string, opts ...*discordgo.ApplicationCommandInteractionDataOption) *discordgo.ApplicationCommandInteractionDataOption {
	return &discordgo.ApplicationCommandInteractionDataOption{Name: name, Type: discordgo.ApplicationCommandOptionSubCommand, Options: opts}
}

func command(guild string, admin bool, name string, opts ...*discordgo.ApplicationCommandInteractionDataOption) *discordgo.Interaction {
	in := &discordgo.Interaction{Type: discordgo.InteractionApplicationCommand, GuildID: guild, Locale: discordgo.EnglishUS, AppID: "123", Token: "tok",
		Data: discordgo.ApplicationCommandInteractionData{Name: name, Options: opts}}
	if guild != "" {
		var perms int64
		if admin {
			perms = discordgo.PermissionManageGuild
		}
		in.Member = &discordgo.Member{User: &discordgo.User{ID: "u1"}, Permissions: perms}
	} else {
		in.User = &discordgo.User{ID: "u1"}
	}
	return in
}

func (e *env) run(t *testing.T, in *discordgo.Interaction) *Reply {
	t.Helper()
	return e.b.Dispatch(context.Background(), in)
}

func text(r *Reply) string {
	var sb strings.Builder
	sb.WriteString(r.Content)
	for _, e := range r.Embeds {
		sb.WriteString("\n" + e.Title + "\n" + e.Description)
		for _, f := range e.Fields {
			sb.WriteString("\n" + f.Name + ": " + f.Value)
		}
		if e.Footer != nil {
			sb.WriteString("\n" + e.Footer.Text)
		}
	}
	return sb.String()
}

func TestPrayerTimesNeedsAPlace(t *testing.T) {
	e := newEnv(t)
	r := e.run(t, command("g1", false, "prayertimes"))
	if !r.Ephemeral || !strings.Contains(r.Content, "No place is set") {
		t.Fatalf("got %q", r.Content)
	}
}

func TestSetupAndPrayerTimes(t *testing.T) {
	e := newEnv(t)
	// members without Manage Server cannot change settings
	r := e.run(t, command("g1", false, "settings", subcmd("place", opt("place", "London"))))
	if !strings.Contains(r.Content, "Only members who can manage") {
		t.Fatalf("non-admin: %q", r.Content)
	}
	r = e.run(t, command("g1", true, "settings", subcmd("place", opt("place", "London"))))
	if !strings.Contains(r.Content, "London, UK") || !strings.Contains(r.Content, "Regent's Park Mosque") || !r.Ephemeral {
		t.Fatalf("set place: %q", r.Content)
	}
	r = e.run(t, command("g1", false, "prayertimes"))
	s := text(r)
	for _, want := range []string{"Prayer times in London, UK", "Times: Regent's Park Mosque (London Central Mosque)", "Fajr: **5:00 am**",
		"Maghrib: ▸ **6:00 pm**", "Europe/London", "Monday 10 May 2027"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
	// the local mosque rule: nothing chosen, so neither method nor asr is sent
	for _, q := range e.api.Requests {
		if strings.Contains(q, "method=") || strings.Contains(q, "asr=") {
			t.Errorf("sent %s with no method chosen", q)
		}
	}
	// an admin's choice is sent, and said to replace the mosque's timetable
	r = e.run(t, command("g1", true, "settings", subcmd("place", opt("place", "London"), opt("method", "mwl"), opt("asr", "hanafi"))))
	if !strings.Contains(r.Content, "Method mwl") || !strings.Contains(r.Content, "replaces the local mosque's timetable") {
		t.Errorf("method choice: %q", r.Content)
	}
	if e.api.Calls("method=mwl") == 0 || e.api.Calls("asr=hanafi") == 0 {
		t.Error("the chosen method was not sent")
	}
	// a member's own place uses that place's local mosque, not the server's method
	r = e.run(t, command("g1", false, "prayertimes", opt("place", "Manchester")))
	if s := text(r); !strings.Contains(s, "Manchester Central Mosque") {
		t.Errorf("typed place: %s", s)
	}
	for _, q := range e.api.Requests {
		if strings.HasPrefix(q, "/Manchester/") && strings.Contains(q, "method=") {
			t.Errorf("server method leaked into a typed place: %s", q)
		}
	}
}

func TestPrayerTimesOtherDayAndFriday(t *testing.T) {
	e := newEnv(t)
	r := e.run(t, command("", false, "prayertimes", opt("place", "London"), opt("date", "friday")))
	s := text(r)
	if !strings.Contains(s, "Friday 14 May 2027") || !strings.Contains(s, "Jumuah: **12:00 pm**") {
		t.Errorf("friday:\n%s", s)
	}
	r = e.run(t, command("", false, "prayertimes", opt("place", "London"), opt("date", "2027-08-01")))
	if s := text(r); !strings.Contains(s, "1 August 2027") {
		t.Errorf("another month:\n%s", s)
	}
	r = e.run(t, command("", false, "prayertimes", opt("place", "London"), opt("date", "soon")))
	if !strings.Contains(r.Content, "YYYY-MM-DD") {
		t.Errorf("bad date: %q", r.Content)
	}
	r = e.run(t, command("", false, "prayertimes", opt("place", "Atlantis")))
	if !strings.Contains(r.Content, "could not find") {
		t.Errorf("unknown place: %q", r.Content)
	}
}

func TestNextPrayerQiblaHijri(t *testing.T) {
	e := newEnv(t)
	r := e.run(t, command("", false, "nextprayer", opt("place", "London")))
	if s := text(r); !strings.Contains(s, "Next prayer: Maghrib") || !strings.Contains(s, "**6:00 pm** · 3 h 00 min") {
		t.Errorf("next:\n%s", s)
	}
	r = e.run(t, command("", false, "qibla", opt("place", "London")))
	if s := text(r); !strings.Contains(s, "119.0°") || !strings.Contains(s, "ESE") || r.Embeds[0].Image == nil {
		t.Errorf("qibla:\n%s", s)
	}
	r = e.run(t, command("", false, "hijri", opt("place", "London")))
	if s := text(r); !strings.Contains(s, "1448") {
		t.Errorf("hijri:\n%s", s)
	}
}

func TestMyPlace(t *testing.T) {
	e := newEnv(t)
	r := e.run(t, command("", false, "myplace", opt("place", "New York")))
	if !strings.Contains(r.Content, "Saved: **New York, NY, US**") || !r.Ephemeral {
		t.Fatalf("save: %q", r.Content)
	}
	r = e.run(t, command("g9", false, "nextprayer")) // a server with no place: the member's own is used
	if s := text(r); !strings.Contains(s, "New York") {
		t.Errorf("own place not used:\n%s", s)
	}
	e.run(t, command("", false, "myplace", opt("forget", true)))
	r = e.run(t, command("g9", false, "nextprayer"))
	if !strings.Contains(r.Content, "No place is set") {
		t.Errorf("after forget: %q", r.Content)
	}
}

func TestRamadanCommand(t *testing.T) {
	e := newEnv(t)
	testNow = time.Date(2027, 2, 10, 12, 0, 0, 0, time.UTC) // 3 Ramadan in the fake calendar
	defer func() { testNow = time.Date(2027, 5, 10, 14, 0, 0, 0, time.UTC) }()
	r := e.run(t, command("", false, "ramadan", opt("place", "London")))
	s := text(r)
	if !strings.Contains(s, "Ramadan 3") || !strings.Contains(s, "Imsak **4:50 am** · Fajr **5:00 am**") || !strings.Contains(s, "6:00 pm") {
		t.Errorf("in Ramadan:\n%s", s)
	}
	testNow = time.Date(2027, 1, 20, 12, 0, 0, 0, time.UTC)
	r = e.run(t, command("", false, "ramadan", opt("place", "London")))
	if s := text(r); !strings.Contains(s, "Monday 8 February 2027") || !strings.Contains(s, "in 19 days") {
		t.Errorf("before Ramadan:\n%s", s)
	}
}

func TestReminderSettings(t *testing.T) {
	e := newEnv(t)
	r := e.run(t, command("g1", true, "settings", subcmd("reminders", opt("channel", "c1"))))
	if !strings.Contains(r.Content, "First set the server's place") {
		t.Fatalf("no place: %q", r.Content)
	}
	e.run(t, command("g1", true, "settings", subcmd("place", opt("place", "London"))))
	r = e.run(t, command("g1", true, "settings", subcmd("reminders", opt("channel", "c1"), opt("role", "r1"),
		opt("prayers", "fajr, magrib isha"), opt("before", 10.0), opt("kahf", true))))
	if !strings.Contains(r.Content, "**Fajr, Maghrib, Isha**") || !strings.Contains(r.Content, "<@&r1>") || !strings.Contains(r.Content, "10 minutes") {
		t.Fatalf("reminders: %q", r.Content)
	}
	rem, ok, _ := e.b.Store.Reminder("g1", "c1")
	if !ok || rem.Prayers != store.BitFajr|store.BitMaghrib|store.BitIsha || rem.PreMinutes != 10 || !rem.Kahf || !rem.Ramadan || rem.Suhoor != 30 {
		t.Errorf("stored %+v", rem)
	}
	// running it again changes only what is given
	e.run(t, command("g1", true, "settings", subcmd("reminders", opt("channel", "c1"), opt("before", 0.0))))
	rem, _, _ = e.b.Store.Reminder("g1", "c1")
	if rem.PreMinutes != 0 || rem.RoleID != "r1" || rem.Prayers != store.BitFajr|store.BitMaghrib|store.BitIsha {
		t.Errorf("update: %+v", rem)
	}
	// another channel for another city
	r = e.run(t, command("g1", true, "settings", subcmd("reminders", opt("channel", "c2"), opt("place", "Manchester"))))
	if !strings.Contains(r.Content, "Manchester Central Mosque") {
		t.Errorf("per-channel place: %q", r.Content)
	}
	r = e.run(t, command("g1", true, "settings", subcmd("reminders", opt("channel", "c3"), opt("prayers", "tahajjud"))))
	if !strings.Contains(r.Content, "is not a prayer") {
		t.Errorf("bad prayer: %q", r.Content)
	}
	r = e.run(t, command("g1", true, "settings", subcmd("show")))
	if s := text(r); !strings.Contains(s, "<#c1>") || !strings.Contains(s, "<#c2>") || !strings.Contains(s, "Manchester") {
		t.Errorf("show:\n%s", s)
	}
	r = e.run(t, command("g1", true, "settings", subcmd("test", opt("channel", "c1"))))
	if !strings.Contains(r.Content, "Posted a sample") || len(e.dc.posts["c1"]) != 1 {
		t.Errorf("test: %q", r.Content)
	}
	if m := e.dc.posts["c1"][0]; len(m.AllowedMentions.Roles) != 0 {
		t.Error("a test post must not ping the role")
	}
	e.dc.err = errors.New("403 Forbidden")
	r = e.run(t, command("g1", true, "settings", subcmd("test", opt("channel", "c1"))))
	if !strings.Contains(r.Content, "could not post") {
		t.Errorf("test failure: %q", r.Content)
	}
	r = e.run(t, command("g1", true, "settings", subcmd("stop", opt("channel", "c1"))))
	if !strings.Contains(r.Content, "stopped") {
		t.Errorf("stop: %q", r.Content)
	}
}

func TestLanguageAndTranslation(t *testing.T) {
	e := newEnv(t)
	e.run(t, command("g1", true, "settings", subcmd("place", opt("place", "London"))))
	r := e.run(t, command("g1", true, "settings", subcmd("language", opt("language", "ur"))))
	if !strings.Contains(r.Content, "اردو") || !strings.Contains(r.Content, "ur.jalandhry") {
		t.Errorf("language: %q", r.Content)
	}
	r = e.run(t, command("g1", false, "prayertimes"))
	if s := text(r); !strings.Contains(s, "فجر") || !strings.Contains(s, "میں اوقاتِ نماز") {
		t.Errorf("Urdu embed:\n%s", s)
	}
	r = e.run(t, command("g1", false, "quran", opt("reference", "1:1")))
	if s := text(r); !strings.Contains(s, "[ur.jalandhry 1:1]") {
		t.Errorf("Urdu translation by default:\n%s", s)
	}
	r = e.run(t, command("g1", true, "settings", subcmd("translation", opt("translation", "nope"))))
	if !strings.Contains(r.Content, "is not a translation") {
		t.Errorf("bad translation: %q", r.Content)
	}
	// a Turkish member in a server with no language set gets Turkish words
	e2 := newEnv(t)
	in := command("", false, "prayertimes", opt("place", "London"))
	in.Locale = discordgo.Turkish
	if s := text(e2.run(t, in)); !strings.Contains(s, "İmsak") && !strings.Contains(s, "Sabah") && !strings.Contains(s, "Öğle") {
		t.Errorf("Turkish member:\n%s", s)
	}
}

func TestQuranAndButtons(t *testing.T) {
	e := newEnv(t)
	r := e.run(t, command("", false, "quran", opt("reference", "2:255-257")))
	s := text(r)
	for _, want := range []string{"Al-Baqarah 2:255-257", "[quran-simple 2:255]", "**256.** [en.sahih 2:256]", "Saheeh International (en)"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
	row := r.Components[0].(discordgo.ActionsRow)
	next := row.Components[1].(discordgo.Button)
	if next.CustomID != "q|2|255|257|en.sahih|1|n" {
		t.Fatalf("next button id %q", next.CustomID)
	}
	press := &discordgo.Interaction{Type: discordgo.InteractionMessageComponent, Locale: discordgo.EnglishUS, User: &discordgo.User{ID: "u"},
		Data: discordgo.MessageComponentInteractionData{CustomID: next.CustomID}}
	r = e.run(t, press)
	if !r.Update || !strings.Contains(text(r), "2:258-260") {
		t.Errorf("next page:\n%s", text(r))
	}
	// across the end of a surah
	press.Data = discordgo.MessageComponentInteractionData{CustomID: "q|1|6|7|en.sahih|0|n"}
	if s := text(e.run(t, press)); !strings.Contains(s, "2:1-2") || strings.Contains(s, "quran-simple") {
		t.Errorf("next surah:\n%s", s)
	}
	for ref, want := range map[string]string{"2:300": "has 286 ayahs", "115:1": "114 surahs", "two": "surah:ayah"} {
		if r := e.run(t, command("", false, "quran", opt("reference", ref))); !strings.Contains(r.Content, want) {
			t.Errorf("%s: %q", ref, r.Content)
		}
	}
	// at most ten ayahs
	if s := text(e.run(t, command("", false, "quran", opt("reference", "2:1-50")))); !strings.Contains(s, "2:1-10") {
		t.Errorf("cap:\n%s", s)
	}
}

func TestTafsirAndRecite(t *testing.T) {
	e := newEnv(t)
	r := e.run(t, command("", false, "tafsir", opt("reference", "2:255")))
	d := r.Embeds[0].Description
	if !strings.Contains(r.Embeds[0].Footer.Text, "Al-Muyassar") || len([]rune(d)) > 4096 || !strings.Contains(d, "Read on") {
		t.Errorf("tafsir: footer %q, %d runes", r.Embeds[0].Footer.Text, len([]rune(d)))
	}
	r = e.run(t, command("", false, "recite", opt("reference", "112:1-4")))
	if len(r.Files) != 4 || r.Files[0].Name != "112-001-alafasy.mp3" {
		t.Fatalf("recite files: %d", len(r.Files))
	}
	surahs, _ := e.q.Surahs(context.Background())
	if e.q.Downloads[0] != "https://audio.globalquran.com/ar.alafasy/mp3/128kbs/"+strconv.Itoa(surahs[111].StartAyah)+".mp3" {
		t.Errorf("audio url %s", e.q.Downloads[0])
	}
	r = e.run(t, command("", false, "recite", opt("reference", "67")))
	if !strings.Contains(r.Embeds[0].URL, "128kbs-surah/67.mp3") {
		t.Errorf("surah link %s", r.Embeds[0].URL)
	}
	r = e.run(t, command("", false, "recite", opt("reference", "67"), opt("reciter", "ar.husary")))
	if !strings.Contains(r.Content, "no whole-surah recording") {
		t.Errorf("husary surah: %q", r.Content)
	}
}

func TestDailyVerseAndReminderPosts(t *testing.T) {
	e := newEnv(t)
	e.run(t, command("g1", true, "settings", subcmd("place", opt("place", "London"))))
	r := e.run(t, command("g1", true, "settings", subcmd("daily-verse", opt("channel", "cv"), opt("hour", 7.0))))
	if !strings.Contains(r.Content, "07:00 (Europe/London)") {
		t.Fatalf("daily verse: %q", r.Content)
	}
	e.run(t, command("g1", true, "settings", subcmd("reminders", opt("channel", "c1"), opt("role", "r1"))))

	// plan and post a day of events through the real runner
	snd := &Sender{Bot: e.b}
	clock := testNow
	runner := &schedule.Runner{Src: e.b.Times.(schedule.Source), DB: e.b.Store, Out: snd, Now: func() time.Time { return clock },
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx := context.Background()
	runner.Start(ctx)
	for end := clock.Add(24 * time.Hour); clock.Before(end); clock = clock.Add(time.Minute) {
		runner.Tick(ctx)
	}
	runner.Stop()

	posts := e.dc.posts["c1"]
	if len(posts) != 5 { // Asr (due at the start), Maghrib, Isha today; Fajr, Dhuhr tomorrow
		t.Fatalf("%d reminder posts, want 5", len(posts))
	}
	m := posts[1]
	if m.Content != "<@&r1>" || len(m.AllowedMentions.Roles) != 1 || !strings.Contains(m.Embeds[0].Title, "Maghrib") ||
		!strings.Contains(m.Embeds[0].Description, "London, UK") || !strings.Contains(m.Embeds[0].Footer.Text, "Regent's Park Mosque") {
		t.Errorf("reminder post: %+v %+v", m, m.Embeds[0])
	}
	if v := e.dc.posts["cv"]; len(v) != 1 || !strings.Contains(v[0].Embeds[0].Author.Name, "Verse of the day") {
		t.Errorf("daily verse posts: %d", len(v))
	}
}

func TestSenderStopsGoneChannels(t *testing.T) {
	s := &Sender{}
	gone := &discordgo.RESTError{Response: &http.Response{StatusCode: 404}, Message: &discordgo.APIErrorMessage{Code: 10003}}
	if err := s.classify("c", gone); !errors.Is(err, schedule.ErrGone) {
		t.Error("unknown channel must stop the channel")
	}
	denied := &discordgo.RESTError{Response: &http.Response{StatusCode: 403}, Message: &discordgo.APIErrorMessage{Code: 50013}}
	for i := 1; i < 5; i++ {
		if err := s.classify("d", denied); errors.Is(err, schedule.ErrGone) {
			t.Fatalf("refusal %d stopped the channel too soon", i)
		}
	}
	if err := s.classify("d", denied); !errors.Is(err, schedule.ErrGone) {
		t.Error("five refusals in a row must stop the channel")
	}
	s.classify("e", denied)
	s.classify("e", nil) // a success resets the count
	for i := 1; i < 5; i++ {
		if err := s.classify("e", denied); errors.Is(err, schedule.ErrGone) {
			t.Fatal("count was not reset")
		}
	}
}

// Discord's limits on command definitions.
func TestCommandDefinitions(t *testing.T) {
	name := regexp.MustCompile(`^[-_a-z0-9]{1,32}$`)
	var check func(path string, opts []*discordgo.ApplicationCommandOption)
	check = func(path string, opts []*discordgo.ApplicationCommandOption) {
		if len(opts) > 25 {
			t.Errorf("%s: %d options", path, len(opts))
		}
		required := true
		for _, o := range opts {
			p := path + " " + o.Name
			if !name.MatchString(o.Name) {
				t.Errorf("%s: bad name", p)
			}
			if n := len([]rune(o.Description)); n < 1 || n > 100 {
				t.Errorf("%s: description is %d characters", p, n)
			}
			if o.Required && !required {
				t.Errorf("%s: a required option after an optional one", p)
			}
			required = o.Required
			if len(o.Choices) > 25 {
				t.Errorf("%s: %d choices", p, len(o.Choices))
			}
			for _, c := range o.Choices {
				if len([]rune(c.Name)) > 100 {
					t.Errorf("%s: choice %q too long", p, c.Name)
				}
			}
			check(p, o.Options)
		}
	}
	cmds := Commands()
	if len(cmds) > 100 {
		t.Fatal("too many commands")
	}
	for _, c := range cmds {
		if !name.MatchString(c.Name) || len(c.Description) > 100 || c.Description == "" {
			t.Errorf("command %s", c.Name)
		}
		check(c.Name, c.Options)
	}
	if b, err := json.Marshal(cmds); err != nil || len(b) > 8000*len(cmds) {
		t.Errorf("commands do not encode: %v", err)
	}
}

func TestInteractionsEndpoint(t *testing.T) {
	e := newEnv(t)
	pub, priv, _ := ed25519.GenerateKey(nil)
	h := &Interactions{Bot: e.b, PublicKey: pub}
	srv := httptest.NewServer(h)
	defer srv.Close()
	post := func(body string, sign bool) (*http.Response, map[string]any) {
		req, _ := http.NewRequest(http.MethodPost, srv.URL, bytes.NewBufferString(body))
		ts := "1700000000"
		sig := ed25519.Sign(priv, []byte(ts+body))
		if !sign {
			sig[0] ^= 0xff
		}
		req.Header.Set("X-Signature-Ed25519", hex.EncodeToString(sig))
		req.Header.Set("X-Signature-Timestamp", ts)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		resp.Body.Close()
		return resp, out
	}
	if resp, _ := post(`{"type":1}`, false); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("bad signature: %d", resp.StatusCode)
	}
	if _, out := post(`{"type":1}`, true); out["type"] != float64(1) {
		t.Errorf("ping: %v", out)
	}
	cmd := `{"type":2,"id":"1","application_id":"123","token":"t","locale":"en-US","user":{"id":"u"},
"data":{"id":"9","name":"prayertimes","type":1,"options":[{"name":"place","type":3,"value":"London"}]}}`
	_, out := post(cmd, true)
	if out["type"] != float64(4) {
		t.Fatalf("command answer type %v", out["type"])
	}
	data := out["data"].(map[string]any)
	embeds := data["embeds"].([]any)
	if !strings.Contains(embeds[0].(map[string]any)["title"].(string), "London") {
		t.Errorf("answer %v", data)
	}
	// a slow answer is deferred, then edited in
	h.Wait = time.Nanosecond
	_, out = post(cmd, true)
	if out["type"] != float64(5) {
		t.Fatalf("slow answer type %v", out["type"])
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		e.dc.mu.Lock()
		n := len(e.dc.edits)
		e.dc.mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the deferred answer was never edited in")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// autocomplete
	ac := `{"type":4,"id":"1","application_id":"123","token":"t","locale":"en-US","user":{"id":"u"},
"data":{"id":"9","name":"quran","type":1,"options":[{"name":"reference","type":3,"value":"1:1"},{"name":"translation","type":3,"value":"urdu","focused":true}]}}`
	_, out = post(ac, true)
	choices := out["data"].(map[string]any)["choices"].([]any)
	if len(choices) != 1 || choices[0].(map[string]any)["value"] != "ur.jalandhry" {
		t.Errorf("autocomplete: %v", choices)
	}
}

func TestInviteURL(t *testing.T) {
	u := InviteURL("1234567890")
	if u != "https://discord.com/oauth2/authorize?client_id=1234567890&scope=bot+applications.commands&permissions=52224" {
		t.Error(u)
	}
}

func TestRemindMe(t *testing.T) {
	e := newEnv(t)
	set := &adhan.Set{}
	set.Put(&adhan.Recording{URL: adhan.StandardURL, Full: []byte("FULL-ADHAN"), Clip: []byte("CLIP")}, nil)
	e.b.Adhan = set

	// no place known yet
	r := e.run(t, command("", false, "remindme", subcmd("on")))
	if !strings.Contains(r.Content, "Which city") {
		t.Fatalf("no place: %q", r.Content)
	}
	r = e.run(t, command("", false, "remindme", subcmd("on", opt("place", "London"), opt("prayers", "fajr, maghrib"))))
	if !strings.Contains(r.Content, "Your reminders are on") || !strings.Contains(r.Content, "**Fajr, Maghrib**, for **London, UK**") || !r.Ephemeral {
		t.Fatalf("on: %q", r.Content)
	}
	if w := e.dc.posts["dm-u1"]; len(w) != 1 || !strings.Contains(w[0].Embeds[0].Title, "Prayer reminders are on") {
		t.Fatalf("welcome DM: %+v", w)
	}
	u, ok, _ := e.b.Store.UserReminder("u1")
	if !ok || u.DMChannelID != "dm-u1" || u.Adhan != "clip" || u.Prayers != store.BitFajr|store.BitMaghrib || u.Method != "" {
		t.Errorf("stored %+v", u)
	}
	if p, _ := e.b.Store.UserPlace("u1"); p != "London" {
		t.Error("the place given is also saved as the member's place")
	}
	// the local mosque rule holds for members too
	for _, q := range e.api.Requests {
		if strings.Contains(q, "method=") || strings.Contains(q, "asr=") {
			t.Errorf("sent %s with no method chosen", q)
		}
	}

	// a day of reminders through the real runner: DMs at Fajr and Maghrib, each with the clip and a button
	snd := &Sender{Bot: e.b}
	clock := testNow
	runner := &schedule.Runner{Src: e.b.Times.(schedule.Source), DB: e.b.Store, Out: snd, Now: func() time.Time { return clock },
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx := context.Background()
	runner.Start(ctx)
	for end := clock.Add(24 * time.Hour); clock.Before(end); clock = clock.Add(time.Minute) {
		runner.Tick(ctx)
	}
	runner.Stop()
	dms := e.dc.posts["dm-u1"][1:]
	if len(dms) != 2 {
		t.Fatalf("%d reminder DMs, want 2 (Maghrib today, Fajr tomorrow)", len(dms))
	}
	for _, m := range dms {
		if len(m.Files) != 1 || m.Files[0].Name != "adhan.mp3" || len(m.Components) != 1 || m.Content != "" {
			t.Errorf("reminder DM: %+v", m)
		}
		b, _ := io.ReadAll(m.Files[0].Reader)
		if string(b) != "CLIP" {
			t.Errorf("attached %q, want the clip", b)
		}
	}
	if !strings.Contains(dms[0].Embeds[0].Title, "Maghrib") || !strings.Contains(dms[0].Embeds[0].Footer.Text, "/remindme off") {
		t.Errorf("first DM: %+v", dms[0].Embeds[0])
	}

	// change only the adhan and add a notice before: the prayers stay
	e.run(t, command("", false, "remindme", subcmd("on", opt("adhan", "off"), opt("before", 10.0))))
	u, _, _ = e.b.Store.UserReminder("u1")
	if u.Adhan != "off" || u.PreMinutes != 10 || u.Prayers != store.BitFajr|store.BitMaghrib || u.Place != "London" {
		t.Errorf("update: %+v", u)
	}
	r = e.run(t, command("", false, "remindme", subcmd("test")))
	last := e.dc.posts["dm-u1"][len(e.dc.posts["dm-u1"])-1]
	if !strings.Contains(r.Content, "Sent you a sample") || len(last.Files) != 0 {
		t.Errorf("test with adhan off: %q, files %d", r.Content, len(last.Files))
	}
	r = e.run(t, command("", false, "remindme", subcmd("show")))
	if !strings.Contains(r.Content, "No audio") || !strings.Contains(r.Content, "10 minutes") {
		t.Errorf("show: %q", r.Content)
	}
	r = e.run(t, command("", false, "remindme", subcmd("off")))
	if !strings.Contains(r.Content, "stopped") {
		t.Errorf("off: %q", r.Content)
	}
	if _, ok, _ := e.b.Store.UserReminder("u1"); ok {
		t.Error("still subscribed after off")
	}
}

func TestRemindMeServerPlaceAndClosedDMs(t *testing.T) {
	e := newEnv(t)
	e.run(t, command("g1", true, "settings", subcmd("place", opt("place", "Manchester"), opt("method", "mwl"))))
	r := e.run(t, command("g1", false, "remindme", subcmd("on")))
	if !strings.Contains(r.Content, "Manchester") {
		t.Fatalf("server place: %q", r.Content)
	}
	if u, _, _ := e.b.Store.UserReminder("u1"); u.Place != "Manchester" || u.Method != "mwl" {
		t.Errorf("a member in a server with a place follows its timetable: %+v", u)
	}
	e2 := newEnv(t)
	e2.dc.err = errors.New("HTTP 403 Forbidden, {\"message\": \"Cannot send messages to this user\", \"code\": 50007}")
	r = e2.run(t, command("", false, "remindme", subcmd("on", opt("place", "London"))))
	if !strings.Contains(r.Content, "can't send you direct messages") {
		t.Errorf("closed DMs: %q", r.Content)
	}
	if _, ok, _ := e2.b.Store.UserReminder("u1"); ok {
		t.Error("nothing should be saved when the bot cannot DM the member")
	}
}

func TestAdhanOnlyOnPrayers(t *testing.T) {
	e := newEnv(t)
	set := &adhan.Set{}
	set.Put(&adhan.Recording{URL: adhan.StandardURL, Full: []byte("F"), Clip: []byte("C")}, &adhan.Recording{URL: adhan.FajrURL, Full: []byte("FF"), Clip: []byte("FC")})
	e.b.Adhan = set
	s := &Sender{Bot: e.b}
	loc, _ := time.LoadLocation("Europe/London")
	base := schedule.Event{UserID: "u", Adhan: "clip", Location: loc, Time: testNow, At: testNow, Place: "London, UK", Query: "London", Timetable: "T"}
	cases := []struct {
		kind   schedule.Kind
		prayer string
		files  int
		name   string
	}{
		{schedule.KindPrayer, "fajr", 1, "adhan-fajr.mp3"},
		{schedule.KindPrayer, "isha", 1, "adhan.mp3"},
		{schedule.KindPrayer, "sunrise", 0, ""},
		{schedule.KindPre, "isha", 0, ""},
		{schedule.KindSuhoor, "", 0, ""},
	}
	for _, c := range cases {
		ev := base
		ev.Kind, ev.Prayer, ev.Label = c.kind, c.prayer, c.prayer
		m := s.Render(context.Background(), ev)
		if len(m.Files) != c.files || c.files == 1 && m.Files[0].Name != c.name {
			t.Errorf("%s %s: %d files", c.kind, c.prayer, len(m.Files))
		}
	}
	// a channel reminder (no member) never carries audio
	ev := base
	ev.UserID, ev.Kind, ev.Prayer, ev.Label = "", schedule.KindPrayer, "isha", "isha"
	if m := s.Render(context.Background(), ev); len(m.Files) != 0 {
		t.Error("channel reminders have no attachment")
	}
}
