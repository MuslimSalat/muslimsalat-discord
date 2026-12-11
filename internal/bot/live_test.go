//go:build live

// Runs the command handlers against the real MuslimSalat and Global Quran APIs (no Discord needed):
//
//	go test -tags live -run Live -v ./internal/bot/
package bot

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/MuslimSalat/muslimsalat-discord/internal/prayer"
	"github.com/MuslimSalat/muslimsalat-discord/internal/quran"
	"github.com/MuslimSalat/muslimsalat-discord/internal/store"
)

func TestLive(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/bot.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ua := "muslimsalat-discord/test"
	b := &Bot{Store: db, Times: prayer.NewService(prayer.NewClient("https://muslimsalat.com", os.Getenv("MUSLIMSALAT_API_KEY"), ua), db, nil),
		Quran: quran.NewClient("https://api.globalquran.com", os.Getenv("GLOBALQURAN_API_KEY"), ua), Discord: &fakeDiscord{},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: time.Now}
	run := func(name string, opts ...any) string {
		var o []*discordgo.ApplicationCommandInteractionDataOption
		for i := 0; i+1 < len(opts); i += 2 {
			o = append(o, opt(opts[i].(string), opts[i+1]))
		}
		r := b.Dispatch(context.Background(), command("", false, name, o...))
		s := text(r)
		t.Logf("/%s %v\n%s\n(files: %d)\n", name, opts, s, len(r.Files))
		return s
	}
	if s := run("prayertimes", "place", "London"); !strings.Contains(s, "Regent's Park Mosque") {
		t.Error("London should follow Regent's Park Mosque")
	}
	if s := run("nextprayer", "place", "Manchester"); !strings.Contains(s, "Times:") {
		t.Error("next prayer")
	}
	run("qibla", "place", "Lahore")
	run("ramadan", "place", "London")
	run("hijri")
	if s := run("quran", "reference", "2:255", "translation", "en.sahih"); !strings.Contains(s, "Allah") {
		t.Error("Ayat al-Kursi")
	}
	run("quran", "reference", "1:1-7", "translation", "ur.jalandhry")
	if s := run("tafsir", "reference", "1:1"); strings.Contains(s, "⚠️") {
		t.Error("tafsir")
	}
	if s := run("recite", "reference", "1:1-2"); strings.Contains(s, "⚠️") {
		t.Error("recite")
	}
	run("recite", "reference", "67")
	ms, err := b.Times.Methods(context.Background())
	if err != nil || len(ms) < 10 {
		t.Errorf("methods: %d %v", len(ms), err)
	}
}
