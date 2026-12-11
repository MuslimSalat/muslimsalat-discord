package schedule

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/MuslimSalat/muslimsalat-discord/internal/store"
)

// ErrGone is returned by a Sender when the channel is gone or the bot may no longer post there.
// The runner then stops everything for that channel.
var ErrGone = errors.New("channel gone or not allowed")

// Sender posts one event (Discord REST in production).
type Sender interface {
	Send(ctx context.Context, e Event) error
}

// Settings is what the runner reads from the database.
type Settings interface {
	ConfigVersion() (int64, error)
	Guilds() (map[string]store.Guild, error)
	Reminders(guildID string) ([]store.Reminder, error)
	Verses(guildID string) ([]store.Verse, error)
	UserReminders() ([]store.UserReminder, error)
	MarkSent(id string, at time.Time) (bool, error)
	PruneSent(before time.Time) error
	DeleteChannel(channelID string) error
}

// Runner keeps the plan and posts each event when its time comes.
type Runner struct {
	Src       Source
	DB        Settings
	Out       Sender
	Log       *slog.Logger
	Horizon   time.Duration // how far ahead to plan (default 26 h)
	Replan    time.Duration // rebuild the plan this often (default 1 h)
	Late      time.Duration // an event later than this is skipped, not posted stale (default 10 min)
	Poll      time.Duration // how often to look for settings changes (default 10 s)
	Workers   int           // posts in flight (default 8)
	PerSec    float64       // posts per second across all servers (default 40; Discord allows 50)
	Now       func() time.Time
	OnPlanned func(PlanResult)

	mu       sync.Mutex
	events   []Event
	next     int // index of the first event not yet due
	plannedV int64
	plannedT time.Time
	planTo   time.Time
	queue    chan Event
	limiter  *rate.Limiter
	wg       sync.WaitGroup
}

func (r *Runner) defaults() {
	if r.Horizon == 0 {
		r.Horizon = 26 * time.Hour
	}
	if r.Replan == 0 {
		r.Replan = time.Hour
	}
	if r.Late == 0 {
		r.Late = 10 * time.Minute
	}
	if r.Poll == 0 {
		r.Poll = 10 * time.Second
	}
	if r.Workers == 0 {
		r.Workers = 8
	}
	if r.PerSec == 0 {
		r.PerSec = 40
	}
	if r.Now == nil {
		r.Now = time.Now
	}
	if r.Log == nil {
		r.Log = slog.Default()
	}
}

// Run plans and posts until ctx ends, then waits for posts in flight.
func (r *Runner) Run(ctx context.Context) {
	r.defaults()
	r.Start(ctx)
	defer r.Stop()
	for {
		wait := r.Tick(ctx)
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// Start launches the posting workers. Run calls it; tests that drive Tick themselves call it too.
func (r *Runner) Start(ctx context.Context) {
	r.defaults()
	r.queue = make(chan Event, 10000)
	r.limiter = rate.NewLimiter(rate.Limit(r.PerSec), int(r.PerSec))
	for i := 0; i < r.Workers; i++ {
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			for e := range r.queue {
				r.post(ctx, e)
			}
		}()
	}
}

// Stop lets the queued posts finish.
func (r *Runner) Stop() {
	close(r.queue)
	r.wg.Wait()
}

// Tick plans again when needed, hands every due event to the workers, and says how long to sleep.
func (r *Runner) Tick(ctx context.Context) time.Duration {
	now := r.Now()
	v, err := r.DB.ConfigVersion()
	if err != nil {
		r.Log.Error("reading settings version", "err", err)
	}
	r.mu.Lock()
	stale := v != r.plannedV || now.Sub(r.plannedT) >= r.Replan || r.planTo.Sub(now) < r.Horizon/2 || r.plannedT.IsZero()
	r.mu.Unlock()
	if stale {
		r.plan(ctx, now, v)
	}

	r.mu.Lock()
	var due []Event
	for r.next < len(r.events) && !r.events[r.next].At.After(now) {
		due = append(due, r.events[r.next])
		r.next++
	}
	wait := r.Poll
	if r.next < len(r.events) {
		if d := r.events[r.next].At.Sub(now); d < wait {
			wait = d
		}
	}
	r.mu.Unlock()

	for _, e := range due {
		if now.Sub(e.At) > r.Late {
			continue // the bot was down at the time: a late adhan is worse than none
		}
		first, err := r.DB.MarkSent(e.ID, e.At)
		if err != nil {
			r.Log.Error("recording an event", "id", e.ID, "err", err)
			continue
		}
		if !first {
			continue // already posted (before a restart, or by the other container during a deploy)
		}
		select {
		case r.queue <- e:
		case <-ctx.Done():
			return 0
		}
	}
	if wait < 0 {
		wait = 0
	}
	return wait
}

func (r *Runner) plan(ctx context.Context, now time.Time, v int64) {
	guilds, err := r.DB.Guilds()
	if err != nil {
		r.Log.Error("reading servers", "err", err)
		return
	}
	rems, err := r.DB.Reminders("")
	if err != nil {
		r.Log.Error("reading reminders", "err", err)
		return
	}
	verses, err := r.DB.Verses("")
	if err != nil {
		r.Log.Error("reading daily verses", "err", err)
		return
	}
	users, err := r.DB.UserReminders()
	if err != nil {
		r.Log.Error("reading members' reminders", "err", err)
		return
	}
	from, to := now.Add(-r.Late), now.Add(r.Horizon)
	res := Plan(ctx, r.Src, Config{Guilds: guilds, Reminders: rems, Verses: verses, Users: users}, from, to)
	for k, err := range res.Failed {
		r.Log.Warn("timetable unavailable; its reminders wait for the next plan", "key", k, "err", err)
	}
	r.mu.Lock()
	r.events, r.next = res.Events, 0
	r.plannedV, r.plannedT, r.planTo = v, now, to
	r.mu.Unlock()
	if err := r.DB.PruneSent(now.Add(-72 * time.Hour)); err != nil {
		r.Log.Warn("pruning sent events", "err", err)
	}
	r.Log.Info("planned", "events", len(res.Events), "reminders", len(rems), "members", len(users), "verses", len(verses), "failed", len(res.Failed))
	if r.OnPlanned != nil {
		r.OnPlanned(res)
	}
}

func (r *Runner) post(ctx context.Context, e Event) {
	if err := r.limiter.Wait(ctx); err != nil {
		return
	}
	err := r.Out.Send(ctx, e)
	switch {
	case err == nil:
	case errors.Is(err, ErrGone):
		r.Log.Info("channel gone; its reminders stop", "guild", e.GuildID, "channel", e.ChannelID)
		if err := r.DB.DeleteChannel(e.ChannelID); err != nil {
			r.Log.Error("removing a gone channel", "err", err)
		}
	default:
		r.Log.Warn("posting failed", "id", e.ID, "err", err)
	}
}

// Pending is how many events are planned and not yet due (for the health page).
func (r *Runner) Pending() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events) - r.next
}
