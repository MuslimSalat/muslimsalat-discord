// Command muslimsalat-discord is the MuslimSalat Discord bot: prayer times from the local mosque's timetable,
// adhan reminders per channel, Ramadan reminders, and the Quran from Global Quran.
//
// Commands arrive over HTTP (the app's Interactions Endpoint URL, /interactions) or, until that is set, over the
// gateway. Reminders are posted over REST by one process at a time: whoever holds the lock file in DATA_DIR.
// During a deploy the new container serves commands at once and takes over reminders when the old one stops.
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/MuslimSalat/muslimsalat-discord/internal/adhan"
	"github.com/MuslimSalat/muslimsalat-discord/internal/bot"
	"github.com/MuslimSalat/muslimsalat-discord/internal/prayer"
	"github.com/MuslimSalat/muslimsalat-discord/internal/quran"
	"github.com/MuslimSalat/muslimsalat-discord/internal/schedule"
	"github.com/MuslimSalat/muslimsalat-discord/internal/store"
)

var version = "dev"

func env(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(log)
	if err := run(log); err != nil {
		log.Error("stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	token := os.Getenv("DISCORD_TOKEN")
	appID := os.Getenv("DISCORD_APP_ID")
	pub, err := hex.DecodeString(os.Getenv("DISCORD_PUBLIC_KEY"))
	if token == "" || appID == "" || len(pub) != ed25519.PublicKeySize {
		return errors.New("DISCORD_TOKEN, DISCORD_APP_ID and DISCORD_PUBLIC_KEY (hex) must be set")
	}
	dataDir := env("DATA_DIR", "/data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	db, err := store.Open(filepath.Join(dataDir, "bot.db"))
	if err != nil {
		return err
	}
	defer db.Close()

	ua := "muslimsalat-discord/" + version
	times := prayer.NewService(prayer.NewClient(env("MUSLIMSALAT_API_URL", "https://muslimsalat.com"), os.Getenv("MUSLIMSALAT_API_KEY"), ua), db, nil)
	qc := quran.NewClient(env("GLOBALQURAN_API_URL", "https://api.globalquran.com"), os.Getenv("GLOBALQURAN_API_KEY"), ua)

	dg, err := discordgo.New("Bot " + token)
	if err != nil {
		return err
	}
	dg.UserAgent = "DiscordBot (https://github.com/MuslimSalat/muslimsalat-discord, " + version + ")"
	dg.Identify.Intents = discordgo.IntentsGuilds

	invite := bot.InviteURL(appID)
	adhanSet := &adhan.Set{}
	go func() { // members' reminders attach the adhan; without it they are still sent, as text
		for i := 0; i < 10; i++ {
			if err := adhanSet.Load(context.Background(), nil); err == nil {
				log.Info("adhan recordings loaded")
				return
			} else {
				log.Warn("loading the adhan recordings", "err", err)
			}
			time.Sleep(time.Minute)
		}
	}()
	b := &bot.Bot{Store: db, Times: times, Quran: qc, Discord: dg, Adhan: adhanSet, Log: log, AppID: appID, InviteURL: invite,
		SupportURL: os.Getenv("SUPPORT_URL")}
	ih := &bot.Interactions{Bot: b, PublicKey: ed25519.PublicKey(pub)}
	sender := &bot.Sender{Bot: b}
	runner := &schedule.Runner{Src: times, DB: db, Out: sender, Log: log}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var leader atomic.Bool
	mux := http.NewServeMux()
	mux.Handle("POST /interactions", ih)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		if err := db.Ping(); err != nil {
			http.Error(w, "database: "+err.Error(), http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "version": version, "reminders_here": leader.Load(), "pending": runner.Pending()})
	})
	mux.HandleFunc("GET /invite", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, invite, http.StatusFound) })
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, invite, http.StatusFound) })
	srv := &http.Server{Addr: ":" + env("PORT", "8080"), Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("http", "err", err)
			stop()
		}
	}()
	log.Info("listening", "addr", srv.Addr, "version", version)

	// Reminders, the gateway and command registration belong to the process holding the lock.
	var lock *os.File
	if env("REMINDERS", "1") == "1" {
		lock, err = waitLock(ctx, filepath.Join(dataDir, "leader.lock"), log)
	} else { // a deploy's trial container: health only
		<-ctx.Done()
		err = ctx.Err()
	}
	if err == nil {
		leader.Store(true)
		log.Info("this process posts the reminders")
		if env("REGISTER_COMMANDS", "1") == "1" {
			register(dg, appID, os.Getenv("TEST_GUILD_ID"), log)
		}
		var shards []*discordgo.Session
		if env("GATEWAY", "1") == "1" {
			shards = openGateway(ctx, dg, ih, db, log)
		}
		runner.Run(ctx) // until SIGTERM
		for _, s := range shards {
			_ = s.Close()
		}
		lock.Close() // the next container takes over
		leader.Store(false)
	}

	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}

// waitLock blocks until this process holds the lock file (or ctx ends).
func waitLock(ctx context.Context, path string, log *slog.Logger) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	logged := false
	for {
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			return f, nil
		}
		if !logged {
			log.Info("another process posts the reminders; waiting to take over")
			logged = true
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func register(dg *discordgo.Session, appID, testGuild string, log *slog.Logger) {
	cmds := bot.Commands()
	if _, err := dg.ApplicationCommandBulkOverwrite(appID, "", cmds); err != nil {
		log.Error("registering commands", "err", err)
	}
	if testGuild != "" { // guild commands appear at once, for testing
		if _, err := dg.ApplicationCommandBulkOverwrite(appID, testGuild, cmds); err != nil {
			log.Error("registering test guild commands", "err", err)
		}
	}
	log.Info("commands registered", "count", len(cmds))
}

// openGateway connects every shard Discord recommends. The gateway keeps the bot shown online, tells us when a
// server removes the bot, and carries commands until the Interactions Endpoint URL is set.
func openGateway(ctx context.Context, dg *discordgo.Session, ih *bot.Interactions, db *store.Store, log *slog.Logger) []*discordgo.Session {
	n := 1
	if gb, err := dg.GatewayBot(); err == nil && gb.Shards > 1 {
		n = gb.Shards
	}
	var out []*discordgo.Session
	for i := 0; i < n; i++ {
		s, _ := discordgo.New(dg.Token)
		s.Identify.Intents = discordgo.IntentsGuilds
		s.ShardID, s.ShardCount = i, n
		s.AddHandler(func(s *discordgo.Session, _ *discordgo.Ready) {
			_ = s.UpdateCustomStatus("Prayer times & Quran · /help")
		})
		s.AddHandler(func(_ *discordgo.Session, g *discordgo.GuildDelete) {
			if g.Unavailable {
				return // an outage, not a removal
			}
			if err := db.DeleteGuild(g.ID); err != nil {
				log.Error("forgetting a server", "err", err)
			}
			log.Info("removed from a server", "guild", g.ID)
		})
		s.AddHandler(func(s *discordgo.Session, ic *discordgo.InteractionCreate) {
			resp, after := ih.Handle(ctx, ic.Interaction)
			if err := s.InteractionRespond(ic.Interaction, resp); err != nil {
				log.Warn("answering over the gateway", "err", err)
				return
			}
			if after != nil {
				go after()
			}
		})
		if err := s.Open(); err != nil {
			log.Error("gateway", "shard", i, "err", err)
			continue
		}
		out = append(out, s)
		if i+1 < n {
			time.Sleep(5500 * time.Millisecond) // one identify per 5 s
		}
	}
	log.Info("gateway open", "shards", strconv.Itoa(len(out))+"/"+fmt.Sprint(n))
	return out
}
