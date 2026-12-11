package schedule

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MuslimSalat/muslimsalat-discord/internal/fake"
	"github.com/MuslimSalat/muslimsalat-discord/internal/prayer"
	"github.com/MuslimSalat/muslimsalat-discord/internal/store"
)

func newStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(t.TempDir() + "/bot.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func utc(s string) time.Time {
	t, err := time.Parse("2006-01-02 15:04", s)
	if err != nil {
		panic(err)
	}
	return t
}

func service(api *fake.API, now time.Time, db prayer.MonthStore) *prayer.Service {
	return prayer.NewService(api, db, func() time.Time { return now })
}

func remind(guild, channel string) store.Reminder {
	return store.Reminder{GuildID: guild, ChannelID: channel, Prayers: store.DefaultPrayers, Ramadan: true, Suhoor: 30}
}

func plan(t *testing.T, api *fake.API, place string, r store.Reminder, from, to time.Time) []Event {
	t.Helper()
	cfg := Config{Guilds: map[string]store.Guild{r.GuildID: {ID: r.GuildID, Place: place}}, Reminders: []store.Reminder{r}}
	res := Plan(context.Background(), service(api, from, nil), cfg, from, to)
	for k, err := range res.Failed {
		t.Fatalf("%s: %v", k, err)
	}
	return res.Events
}

func find(evs []Event, id string) (Event, bool) {
	for _, e := range evs {
		if e.ID == id {
			return e, true
		}
	}
	return Event{}, false
}

// Fajr at 05:00 London is 05:00 UTC in winter and 04:00 UTC in summer; the switch happens on the right night.
func TestLondonSpringForward(t *testing.T) {
	api := fake.New()
	evs := plan(t, api, "London", remind("g", "c"), utc("2027-03-26 12:00"), utc("2027-03-29 12:00"))
	cases := map[string]string{
		"c:2027-03-27:fajr":    "2027-03-27 05:00", // GMT
		"c:2027-03-28:fajr":    "2027-03-28 04:00", // BST from 01:00 UTC that morning
		"c:2027-03-28:maghrib": "2027-03-28 17:00",
		"c:2027-03-29:fajr":    "2027-03-29 04:00",
	}
	for id, want := range cases {
		e, ok := find(evs, id)
		if !ok {
			t.Fatalf("%s not planned", id)
		}
		if !e.At.Equal(utc(want)) {
			t.Errorf("%s at %s UTC, want %s", id, e.At.UTC().Format("2006-01-02 15:04"), want)
		}
		if e.Timetable != "Regent's Park Mosque (London Central Mosque)" {
			t.Errorf("timetable %q", e.Timetable)
		}
	}
}

func TestLondonFallBack(t *testing.T) {
	api := fake.New()
	evs := plan(t, api, "London", remind("g", "c"), utc("2027-10-30 00:00"), utc("2027-11-01 00:00"))
	for id, want := range map[string]string{
		"c:2027-10-30:fajr":  "2027-10-30 04:00", // BST
		"c:2027-10-31:fajr":  "2027-10-31 05:00", // GMT from 01:00 UTC
		"c:2027-10-31:isha":  "2027-10-31 19:30",
		"c:2027-10-30:dhuhr": "2027-10-30 11:00",
	} {
		e, ok := find(evs, id)
		if !ok || !e.At.Equal(utc(want)) {
			t.Errorf("%s = %v (found %v), want %s", id, e.At.UTC(), ok, want)
		}
	}
}

// A wall-clock time that does not exist (inside the spring-forward gap) still fires once, at the moment the
// clocks reach it; a repeated hour in autumn fires once.
func TestDSTGapAndRepeatedHour(t *testing.T) {
	api := fake.New() // Gap City: Fajr 01:30 every day
	evs := plan(t, api, "gapcity", remind("g", "c"), utc("2027-03-27 12:00"), utc("2027-03-29 00:00"))
	e, ok := find(evs, "c:2027-03-28:fajr")
	if !ok {
		t.Fatal("fajr in the gap was not planned")
	}
	if !e.At.Equal(utc("2027-03-28 01:30")) {
		t.Errorf("fajr in the gap at %v UTC, want 01:30 UTC (02:30 BST)", e.At.UTC())
	}
	evs = plan(t, api, "gapcity", remind("g", "c"), utc("2027-10-30 12:00"), utc("2027-11-01 00:00"))
	n := 0
	for _, e := range evs {
		if strings.HasPrefix(e.ID, "c:2027-10-31:fajr") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("repeated hour: %d fajr events, want 1", n)
	}
}

func TestOtherZones(t *testing.T) {
	api := fake.New()
	// New York springs forward on 14 March 2027
	evs := plan(t, api, "New York", remind("g", "c"), utc("2027-03-13 00:00"), utc("2027-03-15 12:00"))
	for id, want := range map[string]string{"c:2027-03-13:fajr": "2027-03-13 10:00", "c:2027-03-14:fajr": "2027-03-14 09:00"} {
		if e, ok := find(evs, id); !ok || !e.At.Equal(utc(want)) {
			t.Errorf("NY %s = %v, want %s", id, e.At.UTC(), want)
		}
	}
	// Sydney falls back on 4 April 2027 (southern hemisphere)
	evs = plan(t, api, "Sydney", remind("g", "c"), utc("2027-04-02 00:00"), utc("2027-04-05 00:00"))
	for id, want := range map[string]string{"c:2027-04-03:dhuhr": "2027-04-03 01:00", "c:2027-04-04:dhuhr": "2027-04-04 02:00"} {
		if e, ok := find(evs, id); !ok || !e.At.Equal(utc(want)) {
			t.Errorf("Sydney %s = %v, want %s", id, e.At.UTC(), want)
		}
	}
	// Karachi has no DST: +5 all year
	evs = plan(t, api, "Karachi", remind("g", "c"), utc("2027-06-01 00:00"), utc("2027-06-02 00:00"))
	if e, ok := find(evs, "c:2027-06-01:maghrib"); !ok || !e.At.Equal(utc("2027-06-01 13:00")) {
		t.Errorf("Karachi maghrib = %v", e.At.UTC())
	}
}

// Planned late in the evening, the next day's Fajr is there; across a month end the next month is fetched;
// each date gets its own event id.
func TestDayAndMonthChange(t *testing.T) {
	api := fake.New()
	// 23:00 on 31 January in London
	evs := plan(t, api, "London", remind("g", "c"), utc("2027-01-31 23:00"), utc("2027-02-01 23:00"))
	if _, ok := find(evs, "c:2027-02-01:fajr"); !ok {
		t.Fatal("tomorrow's Fajr (next month) is missing")
	}
	if _, ok := find(evs, "c:2027-01-31:isha"); ok {
		t.Error("today's Isha has passed and should not be planned")
	}
	if api.Calls("date=2027-02-01") == 0 || api.Calls("date=2027-01-01") == 0 {
		t.Errorf("both months should be fetched: %v", api.Requests)
	}
	// Auckland is UTC+13 in January: at 12:00 UTC on 31 December it is already 1 January there
	evs = plan(t, api, "Auckland", remind("g", "c"), utc("2027-12-31 12:00"), utc("2028-01-01 12:00"))
	// so its 1 January Fajr (05:00 NZDT) is at 16:00 UTC on 31 December, from January's timetable
	e, ok := find(evs, "c:2028-01-01:fajr")
	if !ok || !e.At.Equal(utc("2027-12-31 16:00")) {
		t.Errorf("Auckland fajr on 1 January = %v %v", e.At.UTC(), ok)
	}
	// Honolulu is UTC-10: at 05:00 UTC on 1 March it is still 28 February there
	evs = plan(t, api, "Honolulu", remind("g", "c"), utc("2027-03-01 05:00"), utc("2027-03-02 05:00"))
	if e, ok := find(evs, "c:2027-02-28:isha"); !ok || !e.At.Equal(utc("2027-03-01 05:30")) {
		t.Errorf("Honolulu isha on 28 February = %v %v", e.At.UTC(), ok)
	}
}

func TestFridayAndPrayerChoice(t *testing.T) {
	api := fake.New()
	r := remind("g", "c")
	r.Prayers = store.BitDhuhr | store.BitSunrise
	r.PreMinutes = 10
	r.Kahf = true
	evs := plan(t, api, "London", r, utc("2027-01-08 00:00"), utc("2027-01-09 00:00")) // a Friday
	var kinds []string
	for _, e := range evs {
		kinds = append(kinds, e.ID)
	}
	want := []string{"c:2027-01-08:sunrise", "c:2027-01-08:kahf", "c:2027-01-08:pre-dhuhr", "c:2027-01-08:dhuhr"}
	if strings.Join(kinds, ",") != strings.Join(want, ",") {
		t.Fatalf("events %v, want %v", kinds, want)
	}
	if e, _ := find(evs, "c:2027-01-08:dhuhr"); e.Label != "jumuah" {
		t.Errorf("Friday Dhuhr label %q", e.Label)
	}
	if e, _ := find(evs, "c:2027-01-08:pre-dhuhr"); !e.At.Equal(utc("2027-01-08 11:50")) || e.Kind != KindPre {
		t.Errorf("pre-dhuhr %v", e.At)
	}
	if e, _ := find(evs, "c:2027-01-08:kahf"); !e.At.Equal(utc("2027-01-08 07:30")) {
		t.Errorf("kahf at %v, want an hour after sunrise", e.At)
	}
}

// In Ramadan: a Suhoor reminder before Imsak, Maghrib relabelled Iftar (one message, not two), even for a
// channel that does not post Maghrib otherwise.
func TestRamadan(t *testing.T) {
	api := fake.New() // 1 Ramadan = 8 Feb 2027; London Imsak 04:50
	r := remind("g", "c")
	r.Prayers = store.BitFajr
	evs := plan(t, api, "London", r, utc("2027-02-07 00:00"), utc("2027-02-09 00:00"))
	if _, ok := find(evs, "c:2027-02-07:suhoor"); ok {
		t.Error("no Suhoor reminder before Ramadan")
	}
	s, ok := find(evs, "c:2027-02-08:suhoor")
	if !ok || !s.At.Equal(utc("2027-02-08 04:20")) || s.RamadanDay != 1 {
		t.Errorf("suhoor = %+v", s)
	}
	m, ok := find(evs, "c:2027-02-08:maghrib")
	if !ok || m.Label != "iftar" {
		t.Errorf("iftar = %+v", m)
	}
	n := 0
	for _, e := range evs {
		if strings.HasPrefix(e.ID, "c:2027-02-08:") && e.At.Equal(utc("2027-02-08 18:00")) {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d messages at Maghrib, want 1", n)
	}
	if _, ok := find(evs, "c:2027-02-07:maghrib"); ok {
		t.Error("Maghrib before Ramadan was not chosen for this channel")
	}

	// a server that sights the moon a day later (adjust -1) starts Ramadan on 9 February
	cfg := Config{Guilds: map[string]store.Guild{"g": {ID: "g", Place: "London", HijriAdjust: -1}}, Reminders: []store.Reminder{r}}
	res := Plan(context.Background(), service(api, utc("2027-02-07 00:00"), nil), cfg, utc("2027-02-07 00:00"), utc("2027-02-10 00:00"))
	if _, ok := find(res.Events, "c:2027-02-08:suhoor"); ok {
		t.Error("adjusted -1: no Suhoor on 8 February")
	}
	if e, ok := find(res.Events, "c:2027-02-09:suhoor"); !ok || e.RamadanDay != 1 {
		t.Errorf("adjusted -1: Suhoor on 9 February is day 1, got %+v %v", e.RamadanDay, ok)
	}
}

// Many servers in a few cities: one timetable fetch per city per month, not per server.
func TestManyGuildsShareTimetables(t *testing.T) {
	api := fake.New()
	cities := []string{"London", "london", "New York", "Sydney", "Karachi", "Manchester"}
	cfg := Config{Guilds: map[string]store.Guild{}}
	for i := 0; i < 5000; i++ {
		g := fmt.Sprintf("g%d", i)
		cfg.Guilds[g] = store.Guild{ID: g, Place: cities[i%len(cities)]}
		cfg.Reminders = append(cfg.Reminders, remind(g, "c"+g))
	}
	from := utc("2027-05-10 00:00")
	res := Plan(context.Background(), service(api, from, nil), cfg, from, from.Add(26*time.Hour))
	if len(res.Failed) != 0 {
		t.Fatal(res.Failed)
	}
	if got := len(api.Requests); got > 5 { // 5 distinct cities ("London" = "london"), one month each
		t.Errorf("%d API calls for 5000 servers, want 5: %v", got, api.Requests)
	}
	if len(res.Events) < 5000*5 {
		t.Errorf("only %d events", len(res.Events))
	}
	for i := 1; i < len(res.Events); i++ {
		if res.Events[i].At.Before(res.Events[i-1].At) {
			t.Fatal("events are not in time order")
		}
	}
}

// Never send method or Asr unless an admin chose them (SPEC section 2).
func TestNoMethodUnlessChosen(t *testing.T) {
	api := fake.New()
	cfg := Config{Guilds: map[string]store.Guild{
		"a": {ID: "a", Place: "London"},
		"b": {ID: "b", Place: "Manchester", Method: "mwl", Asr: "hanafi"},
	}, Reminders: []store.Reminder{remind("a", "1"), remind("b", "2"), {GuildID: "a", ChannelID: "3", Place: "Sydney", Prayers: store.DefaultPrayers}}}
	from := utc("2027-05-10 00:00")
	res := Plan(context.Background(), service(api, from, nil), cfg, from, from.Add(time.Hour*20))
	for _, r := range api.Requests {
		hasMethod := strings.Contains(r, "method=") || strings.Contains(r, "asr=")
		if strings.HasPrefix(r, "/Manchester/") != hasMethod {
			t.Errorf("request %s: method/asr only for the server that chose them", r)
		}
	}
	for _, e := range res.Events {
		if e.ChannelID == "2" && e.Timetable != "Method mwl" {
			t.Errorf("chosen method not shown: %q", e.Timetable)
		}
	}
}

// ---------- the runner ----------

type sink struct {
	mu   sync.Mutex
	sent map[string]int
	gone map[string]bool
}

func (s *sink) Send(_ context.Context, e Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gone[e.ChannelID] {
		return fmt.Errorf("%w: test", ErrGone)
	}
	s.sent[e.ID]++
	return nil
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// A simulated day and a half for 1,000 servers in several cities, with two runners sharing the database the way the old
// and new containers do during a deploy: every reminder is posted exactly once, on time.
func TestRunnerPostsEachEventOnce(t *testing.T) {
	db := newStore(t)
	api := fake.New()
	cities := []string{"London", "New York", "Sydney", "Karachi", "Auckland"}
	for i := 0; i < 1000; i++ {
		g := fmt.Sprintf("g%d", i)
		if err := db.SaveGuild(store.Guild{ID: g, Place: cities[i%len(cities)]}); err != nil {
			t.Fatal(err)
		}
		if err := db.PutReminder(remind(g, "c"+g)); err != nil {
			t.Fatal(err)
		}
	}
	now := utc("2027-03-27 12:00") // across London's DST change
	clock := func() time.Time { return now }
	src := service(api, now, db)
	out := &sink{sent: map[string]int{}}
	mk := func() *Runner {
		return &Runner{Src: src, DB: db, Out: out, Log: quiet(), Now: clock, PerSec: 1e6, Workers: 4}
	}
	r1, r2 := mk(), mk()
	ctx := context.Background()
	r1.Start(ctx)
	r2.Start(ctx)
	end := now.Add(36 * time.Hour)
	for ; now.Before(end); now = now.Add(2 * time.Minute) { // the real runner wakes at each event; 2 min is within the 10 min grace
		r1.Tick(ctx)
		r2.Tick(ctx)
	}
	r1.Stop()
	r2.Stop()

	if len(out.sent) == 0 {
		t.Fatal("nothing was posted")
	}
	for id, n := range out.sent {
		if n != 1 {
			t.Errorf("%s posted %d times", id, n)
		}
	}
	// every server gets five prayers a day: 36 h covers at least seven prayers each
	per := map[string]int{}
	for id := range out.sent {
		per[strings.SplitN(id, ":", 2)[0]]++
	}
	if len(per) != 1000 {
		t.Errorf("%d channels got reminders, want 1000", len(per))
	}
	for ch, n := range per {
		if n < 6 { // Sydney: 23:00 to 11:00 a day later is six prayers
			t.Errorf("%s got only %d reminders in 36 h", ch, n)
		}
	}
	if c := len(api.Requests); c > 12 {
		t.Errorf("%d API calls for 1000 servers over 36 h", c)
	}
	if out.sent["cg0:2027-03-28:fajr"] != 1 {
		t.Error("London Fajr on the DST morning was not posted")
	}
}

// A reminder whose time passed while the bot was down is skipped, not posted late; one within the grace
// period is still posted.
func TestRunnerSkipsStale(t *testing.T) {
	db := newStore(t)
	api := fake.New()
	_ = db.SaveGuild(store.Guild{ID: "g", Place: "London"})
	_ = db.PutReminder(remind("g", "c"))
	out := &sink{sent: map[string]int{}}
	now := utc("2027-06-01 12:05") // Dhuhr (11:00 UTC) long gone; Asr at 14:00 UTC
	r := &Runner{Src: service(api, now, db), DB: db, Out: out, Log: quiet(), Now: func() time.Time { return now }}
	ctx := context.Background()
	r.Start(ctx)
	r.Tick(ctx)
	now = utc("2027-06-01 14:07") // started late: Asr 7 minutes ago is still posted
	r.Tick(ctx)
	r.Stop()
	if out.sent["c:2027-06-01:dhuhr"] != 0 {
		t.Error("a Dhuhr reminder an hour late was posted")
	}
	if out.sent["c:2027-06-01:asr"] != 1 {
		t.Errorf("Asr 7 minutes late should be posted: %v", out.sent)
	}
}

func TestRunnerDropsGoneChannels(t *testing.T) {
	db := newStore(t)
	api := fake.New()
	_ = db.SaveGuild(store.Guild{ID: "g", Place: "London"})
	_ = db.PutReminder(remind("g", "dead"))
	_ = db.PutReminder(remind("g", "alive"))
	out := &sink{sent: map[string]int{}, gone: map[string]bool{"dead": true}}
	now := utc("2027-06-01 10:59")
	r := &Runner{Src: service(api, now, db), DB: db, Out: out, Log: quiet(), Now: func() time.Time { return now }}
	ctx := context.Background()
	r.Start(ctx)
	r.Tick(ctx)
	now = utc("2027-06-01 11:00")
	r.Tick(ctx)
	r.Stop()
	rems, _ := db.Reminders("g")
	if len(rems) != 1 || rems[0].ChannelID != "alive" {
		t.Errorf("reminders left: %+v", rems)
	}
}

// When settings change, the next tick plans again.
func TestRunnerReplansOnChange(t *testing.T) {
	db := newStore(t)
	api := fake.New()
	_ = db.SaveGuild(store.Guild{ID: "g", Place: "London"})
	now := utc("2027-06-01 10:00")
	r := &Runner{Src: service(api, now, db), DB: db, Out: &sink{sent: map[string]int{}}, Log: quiet(), Now: func() time.Time { return now }}
	ctx := context.Background()
	r.Start(ctx)
	defer r.Stop()
	r.Tick(ctx)
	if r.Pending() != 0 {
		t.Fatalf("pending %d with no reminders", r.Pending())
	}
	_ = db.PutReminder(remind("g", "c"))
	if wait := r.Tick(ctx); wait <= 0 {
		t.Errorf("wait %v", wait)
	}
	if r.Pending() == 0 {
		t.Error("the new reminder was not planned")
	}
}

func TestAPIDownUsesStoredMonth(t *testing.T) {
	db := newStore(t)
	api := fake.New()
	now := utc("2027-06-01 10:00")
	if _, err := service(api, now, db).Window(context.Background(), prayer.Key{Place: "London"}, now, now); err != nil {
		t.Fatal(err)
	}
	// a restart while the API is down: the stored month is used
	api.Fail = errors.New("down")
	t2, err := service(api, now.Add(time.Hour), db).Window(context.Background(), prayer.Key{Place: "London"}, now, now)
	if err != nil || len(t2.Days) != 1 {
		t.Fatalf("stored month not used: %v (%d days)", err, len(t2.Days))
	}
	// ... even when it is older than the refresh age
	s := service(api, now.Add(10*24*time.Hour), db)
	if _, err := s.Month(context.Background(), prayer.Key{Place: "London"}, now); err != nil {
		t.Fatalf("stale month not used while the API is down: %v", err)
	}
}
