// Package schedule turns every server's reminder settings into a list of timed events and posts each one once.
//
// How it scales: servers that share a place share one cached month of times (prayer.Service), so planning
// 10,000 servers in 300 cities needs 300 timetables, fetched about once a month each. The plan covers the
// next day and is rebuilt every hour and whenever settings change; between rebuilds the runner only sleeps
// until the next event. Each event has a stable ID recorded in the database before it is posted, so a restart,
// a replan or a second container during a deploy never posts it twice.
package schedule

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/MuslimSalat/muslimsalat-discord/internal/prayer"
	"github.com/MuslimSalat/muslimsalat-discord/internal/store"
)

// Kind of event.
type Kind string

const (
	KindPrayer Kind = "prayer" // the time of a prayer (adhan reminder)
	KindPre    Kind = "pre"    // a notice some minutes before a prayer
	KindSuhoor Kind = "suhoor" // Ramadan: minutes before Imsak
	KindKahf   Kind = "kahf"   // Friday: read Surah al-Kahf
	KindVerse  Kind = "verse"  // the daily verse
)

// Event is one message to post. It carries everything needed to write the message, so posting needs no API call
// (apart from the daily verse's text, which is cached per day and translation).
type Event struct {
	ID        string
	At        time.Time
	Kind      Kind
	GuildID   string
	ChannelID string
	RoleID    string

	Prayer     string // fajr..isha
	Label      string // "jumuah" on Friday's Dhuhr, "iftar" on Ramadan's Maghrib, else the prayer
	Time       time.Time
	Lead       int // minutes, for KindPre and KindSuhoor
	Imsak      prayer.Clock
	Fajr       prayer.Clock
	RamadanDay int // day of Ramadan, 0 outside it

	Place     string // "London, UK"
	Query     string // the place as set ("london", "51.5074,-0.1278"), for links
	Timetable string // whose timetable: always shown
	Location  *time.Location

	Guild       store.Guild
	Translation string // KindVerse

	UserID string // a member's own reminder, sent as a direct message
	Adhan  string // for a member's reminder: clip, full or off
}

// Source gives the days for a timetable (prayer.Service in production).
type Source interface {
	Window(ctx context.Context, k prayer.Key, from, to time.Time) (*prayer.Times, error)
}

// Config is a snapshot of every server's settings.
type Config struct {
	Guilds    map[string]store.Guild
	Reminders []store.Reminder
	Verses    []store.Verse
	Users     []store.UserReminder
}

// KeyFor is the timetable a reminder follows: its own place (with only the method/Asr it chose), else the
// server's place and the server's choices. Nothing is filled in from defaults (SPEC section 2).
func KeyFor(r store.Reminder, g store.Guild) prayer.Key {
	if r.Place != "" {
		return prayer.Key{Place: r.Place, Method: r.Method, Asr: r.Asr}
	}
	return prayer.Key{Place: g.Place, Method: g.Method, Asr: g.Asr}
}

// GuildKey is the server's own timetable.
func GuildKey(g store.Guild) prayer.Key {
	return prayer.Key{Place: g.Place, Method: g.Method, Asr: g.Asr}
}

// PlanResult is the events in [from, to), sorted by time, and the reminders that could not be planned.
type PlanResult struct {
	Events []Event
	Failed map[string]error // timetable key → error (place not found, API down)
}

// Plan builds every event in [from, to).
func Plan(ctx context.Context, src Source, cfg Config, from, to time.Time) PlanResult {
	res := PlanResult{Failed: map[string]error{}}
	// one Window per distinct timetable, however many servers use it
	windows := map[string]*prayer.Times{}
	window := func(k prayer.Key) (*prayer.Times, error) {
		ks := k.String()
		if t, ok := windows[ks]; ok {
			return t, nil
		}
		if err, ok := res.Failed[ks]; ok {
			return nil, err
		}
		// two extra days each side: Hijri adjustment looks at neighbouring rows
		t, err := src.Window(ctx, k, from.Add(-50*time.Hour), to.Add(50*time.Hour))
		if err != nil {
			res.Failed[ks] = err
			return nil, err
		}
		windows[ks] = t
		return t, nil
	}

	for _, r := range cfg.Reminders {
		g := cfg.Guilds[r.GuildID]
		g.ID = r.GuildID
		k := KeyFor(r, g)
		if !k.Valid() {
			continue
		}
		t, err := window(k)
		if err != nil {
			continue
		}
		res.Events = append(res.Events, planReminder(r, g, k, t, from, to)...)
	}
	for _, u := range cfg.Users {
		k := prayer.Key{Place: u.Place, Method: u.Method, Asr: u.Asr}
		if !k.Valid() || u.DMChannelID == "" {
			continue
		}
		t, err := window(k)
		if err != nil {
			continue
		}
		r := store.Reminder{ChannelID: u.DMChannelID, Place: u.Place, Prayers: u.Prayers, PreMinutes: u.PreMinutes, Ramadan: u.Ramadan, Suhoor: u.Suhoor}
		g := store.Guild{Lang: u.Lang, Clock24: u.Clock24}
		for _, e := range planReminder(r, g, k, t, from, to) {
			e.UserID, e.Adhan = u.UserID, u.Adhan
			res.Events = append(res.Events, e)
		}
	}
	for _, v := range cfg.Verses {
		g := cfg.Guilds[v.GuildID]
		g.ID = v.GuildID
		loc, place := time.UTC, ""
		if k := GuildKey(g); k.Valid() {
			if t, err := window(k); err == nil {
				loc, place = t.Loc, t.Info.Name
			}
		}
		res.Events = append(res.Events, planVerse(v, g, loc, place, from, to)...)
	}
	sort.SliceStable(res.Events, func(i, j int) bool { return res.Events[i].At.Before(res.Events[j].At) })
	return res
}

// AdjustedHijri is the Hijri date of a day after the server's moon-sighting adjustment: the API's Hijri date of
// the day adj days later (or earlier). Without that row it falls back to the day's own.
func AdjustedHijri(days []prayer.Day, i, adj int) prayer.Hijri {
	if adj == 0 {
		return days[i].Hijri
	}
	want := days[i].Date.AddDate(0, 0, adj)
	for _, d := range days {
		if d.Date.Year() == want.Year() && d.Date.YearDay() == want.YearDay() && d.Hijri.OK() {
			return d.Hijri
		}
	}
	return days[i].Hijri
}

func planReminder(r store.Reminder, g store.Guild, k prayer.Key, t *prayer.Times, from, to time.Time) []Event {
	var out []Event
	base := Event{GuildID: r.GuildID, ChannelID: r.ChannelID, RoleID: r.RoleID, Place: t.Info.Name, Query: k.Place,
		Timetable: t.Info.MethodName, Location: t.Loc, Guild: g}
	add := func(e Event) {
		if !e.At.Before(from) && e.At.Before(to) {
			out = append(out, e)
		}
	}
	for i, d := range t.Days {
		h := AdjustedHijri(t.Days, i, g.HijriAdjust)
		ramadan := h.IsRamadan()
		date := d.Date.Format("2006-01-02")
		rday := 0
		if ramadan {
			rday = h.Day
		}
		friday := d.Date.Weekday() == time.Friday
		for _, p := range prayer.Order {
			c := d.Get(p)
			if !c.OK {
				continue
			}
			on := r.Prayers&store.PrayerBit(p) != 0
			iftar := p == prayer.Maghrib && ramadan && r.Ramadan
			if !on && !iftar {
				continue
			}
			label := p
			switch {
			case p == prayer.Dhuhr && friday:
				label = "jumuah"
			case iftar:
				label = "iftar" // Iftar is at Maghrib: one message, relabelled, never two (SPEC section 3)
			}
			e := base
			e.Kind, e.Prayer, e.Label, e.Time, e.At, e.RamadanDay = KindPrayer, p, label, c.At, c.At, rday
			e.ID = fmt.Sprintf("%s:%s:%s", r.ChannelID, date, p)
			add(e)
			if r.PreMinutes > 0 && p != prayer.Sunrise {
				pe := e
				pe.Kind, pe.Lead = KindPre, r.PreMinutes
				pe.At = c.At.Add(-time.Duration(r.PreMinutes) * time.Minute)
				pe.ID = fmt.Sprintf("%s:%s:pre-%s", r.ChannelID, date, p)
				add(pe)
			}
		}
		if ramadan && r.Ramadan && r.Suhoor > 0 {
			stop := d.Imsak
			if !stop.OK {
				stop = d.Fajr
			}
			if stop.OK {
				e := base
				e.Kind, e.Lead, e.Imsak, e.Fajr, e.Time, e.RamadanDay = KindSuhoor, r.Suhoor, d.Imsak, d.Fajr, stop.At, rday
				e.At = stop.At.Add(-time.Duration(r.Suhoor) * time.Minute)
				e.ID = fmt.Sprintf("%s:%s:suhoor", r.ChannelID, date)
				add(e)
			}
		}
		if r.Kahf && friday {
			// Friday morning: an hour after sunrise, or 9:00 where the sun does not rise
			at := time.Date(d.Date.Year(), d.Date.Month(), d.Date.Day(), 9, 0, 0, 0, t.Loc)
			if d.Sunrise.OK {
				at = d.Sunrise.At.Add(time.Hour)
			}
			e := base
			e.Kind, e.At, e.Time = KindKahf, at, at
			e.ID = fmt.Sprintf("%s:%s:kahf", r.ChannelID, date)
			add(e)
		}
	}
	return out
}

func planVerse(v store.Verse, g store.Guild, loc *time.Location, place string, from, to time.Time) []Event {
	var out []Event
	lf := from.In(loc)
	for day := time.Date(lf.Year(), lf.Month(), lf.Day()-1, 0, 0, 0, 0, loc); day.Before(to); day = day.AddDate(0, 0, 1) {
		at := time.Date(day.Year(), day.Month(), day.Day(), v.Hour, 0, 0, 0, loc)
		if at.Before(from) || !at.Before(to) {
			continue
		}
		out = append(out, Event{ID: fmt.Sprintf("%s:%s:verse", v.ChannelID, day.Format("2006-01-02")), At: at, Time: at,
			Kind: KindVerse, GuildID: v.GuildID, ChannelID: v.ChannelID, Place: place, Location: loc, Guild: g, Translation: v.Translation})
	}
	return out
}
