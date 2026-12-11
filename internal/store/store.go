// Package store keeps each server's settings, the reminders it asked for, members' own places, cached
// timetables and the record of what was posted, in one SQLite file (WAL mode, safe for the two containers
// that run side by side for a few seconds during a deploy).
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Guild is one server's settings. Method and Asr are empty unless an admin chose one: empty means the local
// mosque's timetable (apps/SPEC.md section 2).
type Guild struct {
	ID          string
	Place       string
	Method      string
	Asr         string
	Lang        string // one of i18n's codes; empty: each member's Discord language
	Translation string // Global Quran edition id; empty: by language
	HijriAdjust int    // -2..+2 days, for local moon sighting
	Clock24     bool
}

// Prayer bits for Reminder.Prayers.
const (
	BitFajr uint8 = 1 << iota
	BitSunrise
	BitDhuhr
	BitAsr
	BitMaghrib
	BitIsha
)

// DefaultPrayers is the five prayers; sunrise is off by default and never has an adhan (SPEC section 3).
const DefaultPrayers = BitFajr | BitDhuhr | BitAsr | BitMaghrib | BitIsha

// PrayerBit maps a prayer name to its bit.
func PrayerBit(name string) uint8 {
	switch name {
	case "fajr":
		return BitFajr
	case "sunrise":
		return BitSunrise
	case "dhuhr":
		return BitDhuhr
	case "asr":
		return BitAsr
	case "maghrib":
		return BitMaghrib
	case "isha":
		return BitIsha
	}
	return 0
}

// Reminder posts in one channel at each chosen prayer. Place empty: the server's place (and its method/Asr).
type Reminder struct {
	GuildID    string
	ChannelID  string
	Place      string
	Method     string
	Asr        string
	RoleID     string
	Prayers    uint8
	PreMinutes int  // a gentle notice this many minutes before each prayer; 0: off
	Ramadan    bool // Suhoor reminder, and Maghrib relabelled Iftar, in Ramadan
	Suhoor     int  // minutes before Imsak for the Suhoor reminder
	Kahf       bool // Friday reminder to read Surah al-Kahf
}

// UserReminder is a member's own subscription: a direct message at each chosen prayer, wherever they are on
// Discord. Place is the member's (with a method or Asr only if they chose one).
type UserReminder struct {
	UserID      string
	DMChannelID string
	Place       string
	Method      string
	Asr         string
	Prayers     uint8
	PreMinutes  int
	Ramadan     bool
	Suhoor      int
	Adhan       string // clip (the opening of the adhan, attached), full, or off
	Lang        string
	Clock24     bool
}

// Verse posts one ayah a day in a channel at an hour of the server's local time.
type Verse struct {
	GuildID     string
	ChannelID   string
	Hour        int
	Translation string
}

type Store struct{ db *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS guilds (
  guild_id TEXT PRIMARY KEY, place TEXT NOT NULL DEFAULT '', method TEXT NOT NULL DEFAULT '', asr TEXT NOT NULL DEFAULT '',
  lang TEXT NOT NULL DEFAULT '', translation TEXT NOT NULL DEFAULT '', hijri_adjust INTEGER NOT NULL DEFAULT 0,
  clock24 INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS reminders (
  guild_id TEXT NOT NULL, channel_id TEXT NOT NULL, place TEXT NOT NULL DEFAULT '', method TEXT NOT NULL DEFAULT '',
  asr TEXT NOT NULL DEFAULT '', role_id TEXT NOT NULL DEFAULT '', prayers INTEGER NOT NULL, pre_minutes INTEGER NOT NULL DEFAULT 0,
  ramadan INTEGER NOT NULL DEFAULT 1, suhoor INTEGER NOT NULL DEFAULT 30, kahf INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (guild_id, channel_id));
CREATE TABLE IF NOT EXISTS verses (
  guild_id TEXT PRIMARY KEY, channel_id TEXT NOT NULL, hour INTEGER NOT NULL, translation TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS users (user_id TEXT PRIMARY KEY, place TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS user_reminders (
  user_id TEXT PRIMARY KEY, dm_channel_id TEXT NOT NULL, place TEXT NOT NULL, method TEXT NOT NULL DEFAULT '',
  asr TEXT NOT NULL DEFAULT '', prayers INTEGER NOT NULL, pre_minutes INTEGER NOT NULL DEFAULT 0, ramadan INTEGER NOT NULL DEFAULT 1,
  suhoor INTEGER NOT NULL DEFAULT 30, adhan TEXT NOT NULL DEFAULT 'clip', lang TEXT NOT NULL DEFAULT '', clock24 INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS months (key TEXT NOT NULL, month TEXT NOT NULL, body BLOB NOT NULL, fetched_at INTEGER NOT NULL,
  PRIMARY KEY (key, month));
CREATE TABLE IF NOT EXISTS sent (id TEXT PRIMARY KEY, at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS sent_at ON sent (at);
CREATE TABLE IF NOT EXISTS meta (k TEXT PRIMARY KEY, v INTEGER NOT NULL);
INSERT OR IGNORE INTO meta (k, v) VALUES ('config_version', 0);
`

// Open opens (and creates) the database. path ":memory:" is for tests.
func Open(path string) (*Store, error) {
	dsn := path
	if path != ":memory:" {
		dsn = "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if path == ":memory:" {
		db.SetMaxOpenConns(1) // one connection, or each would get its own empty database
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("database schema: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Ping() error { return s.db.Ping() }

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// bump marks that settings changed, so every running scheduler plans again.
func bump(tx *sql.Tx) error {
	_, err := tx.Exec(`UPDATE meta SET v = v + 1 WHERE k = 'config_version'`)
	return err
}

func (s *Store) write(f func(tx *sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if err := f(tx); err != nil {
		tx.Rollback()
		return err
	}
	if err := bump(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// ConfigVersion changes whenever any settings change.
func (s *Store) ConfigVersion() (int64, error) {
	var v int64
	err := s.db.QueryRow(`SELECT v FROM meta WHERE k = 'config_version'`).Scan(&v)
	return v, err
}

// ---------- guilds ----------

// Guild returns a server's settings; a server never set up gets the zero settings with its ID.
func (s *Store) Guild(id string) (Guild, error) {
	g := Guild{ID: id}
	var c24 int
	err := s.db.QueryRow(`SELECT place, method, asr, lang, translation, hijri_adjust, clock24 FROM guilds WHERE guild_id = ?`, id).
		Scan(&g.Place, &g.Method, &g.Asr, &g.Lang, &g.Translation, &g.HijriAdjust, &c24)
	if errors.Is(err, sql.ErrNoRows) {
		return g, nil
	}
	g.Clock24 = c24 == 1
	return g, err
}

func (s *Store) SaveGuild(g Guild) error {
	return s.write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO guilds (guild_id, place, method, asr, lang, translation, hijri_adjust, clock24, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (guild_id) DO UPDATE SET place = excluded.place, method = excluded.method, asr = excluded.asr, lang = excluded.lang,
 translation = excluded.translation, hijri_adjust = excluded.hijri_adjust, clock24 = excluded.clock24, updated_at = excluded.updated_at`,
			g.ID, g.Place, g.Method, g.Asr, g.Lang, g.Translation, g.HijriAdjust, b2i(g.Clock24), time.Now().Unix())
		return err
	})
}

// Guilds returns every server that has settings.
func (s *Store) Guilds() (map[string]Guild, error) {
	rows, err := s.db.Query(`SELECT guild_id, place, method, asr, lang, translation, hijri_adjust, clock24 FROM guilds`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Guild{}
	for rows.Next() {
		var g Guild
		var c24 int
		if err := rows.Scan(&g.ID, &g.Place, &g.Method, &g.Asr, &g.Lang, &g.Translation, &g.HijriAdjust, &c24); err != nil {
			return nil, err
		}
		g.Clock24 = c24 == 1
		out[g.ID] = g
	}
	return out, rows.Err()
}

// DeleteGuild forgets everything about a server (it removed the bot).
func (s *Store) DeleteGuild(id string) error {
	return s.write(func(tx *sql.Tx) error {
		for _, t := range []string{"guilds", "reminders", "verses"} {
			if _, err := tx.Exec(`DELETE FROM `+t+` WHERE guild_id = ?`, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// ---------- reminders ----------

const reminderCols = `guild_id, channel_id, place, method, asr, role_id, prayers, pre_minutes, ramadan, suhoor, kahf`

func scanReminder(sc interface{ Scan(...any) error }) (Reminder, error) {
	var r Reminder
	var p, ram, kahf int
	err := sc.Scan(&r.GuildID, &r.ChannelID, &r.Place, &r.Method, &r.Asr, &r.RoleID, &p, &r.PreMinutes, &ram, &r.Suhoor, &kahf)
	r.Prayers, r.Ramadan, r.Kahf = uint8(p), ram == 1, kahf == 1
	return r, err
}

func (s *Store) PutReminder(r Reminder) error {
	return s.write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT OR REPLACE INTO reminders (`+reminderCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.GuildID, r.ChannelID, r.Place, r.Method, r.Asr, r.RoleID, int(r.Prayers), r.PreMinutes, b2i(r.Ramadan), r.Suhoor, b2i(r.Kahf))
		return err
	})
}

func (s *Store) Reminder(guildID, channelID string) (Reminder, bool, error) {
	r, err := scanReminder(s.db.QueryRow(`SELECT `+reminderCols+` FROM reminders WHERE guild_id = ? AND channel_id = ?`, guildID, channelID))
	if errors.Is(err, sql.ErrNoRows) {
		return Reminder{}, false, nil
	}
	return r, err == nil, err
}

// Reminders returns one server's reminders, or every server's with guildID "".
func (s *Store) Reminders(guildID string) ([]Reminder, error) {
	q, args := `SELECT `+reminderCols+` FROM reminders`, []any{}
	if guildID != "" {
		q += ` WHERE guild_id = ?`
		args = append(args, guildID)
	}
	rows, err := s.db.Query(q+` ORDER BY guild_id, channel_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Reminder
	for rows.Next() {
		r, err := scanReminder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) DeleteReminder(guildID, channelID string) (bool, error) {
	var n int64
	err := s.write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`DELETE FROM reminders WHERE guild_id = ? AND channel_id = ?`, guildID, channelID)
		if err == nil {
			n, _ = res.RowsAffected()
		}
		return err
	})
	return n > 0, err
}

// DeleteChannel stops everything posted in a channel the bot can no longer use.
func (s *Store) DeleteChannel(channelID string) error {
	return s.write(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM reminders WHERE channel_id = ?`, channelID); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM user_reminders WHERE dm_channel_id = ?`, channelID); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM verses WHERE channel_id = ?`, channelID)
		return err
	})
}

// ---------- daily verse ----------

func (s *Store) PutVerse(v Verse) error {
	return s.write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT OR REPLACE INTO verses (guild_id, channel_id, hour, translation) VALUES (?, ?, ?, ?)`,
			v.GuildID, v.ChannelID, v.Hour, v.Translation)
		return err
	})
}

func (s *Store) DeleteVerse(guildID string) (bool, error) {
	var n int64
	err := s.write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`DELETE FROM verses WHERE guild_id = ?`, guildID)
		if err == nil {
			n, _ = res.RowsAffected()
		}
		return err
	})
	return n > 0, err
}

// Verses returns one server's daily verse setting, or all of them with guildID "".
func (s *Store) Verses(guildID string) ([]Verse, error) {
	q, args := `SELECT guild_id, channel_id, hour, translation FROM verses`, []any{}
	if guildID != "" {
		q += ` WHERE guild_id = ?`
		args = append(args, guildID)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Verse
	for rows.Next() {
		var v Verse
		if err := rows.Scan(&v.GuildID, &v.ChannelID, &v.Hour, &v.Translation); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// ---------- members ----------

func (s *Store) UserPlace(userID string) (string, error) {
	var p string
	err := s.db.QueryRow(`SELECT place FROM users WHERE user_id = ?`, userID).Scan(&p)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return p, err
}

// SetUserPlace saves a member's own place; "" forgets it.
func (s *Store) SetUserPlace(userID, place string) error {
	if place == "" {
		_, err := s.db.Exec(`DELETE FROM users WHERE user_id = ?`, userID)
		return err
	}
	_, err := s.db.Exec(`INSERT OR REPLACE INTO users (user_id, place) VALUES (?, ?)`, userID, place)
	return err
}

// ---------- members' own reminders ----------

const userReminderCols = `user_id, dm_channel_id, place, method, asr, prayers, pre_minutes, ramadan, suhoor, adhan, lang, clock24`

func scanUserReminder(sc interface{ Scan(...any) error }) (UserReminder, error) {
	var u UserReminder
	var p, ram, c24 int
	err := sc.Scan(&u.UserID, &u.DMChannelID, &u.Place, &u.Method, &u.Asr, &p, &u.PreMinutes, &ram, &u.Suhoor, &u.Adhan, &u.Lang, &c24)
	u.Prayers, u.Ramadan, u.Clock24 = uint8(p), ram == 1, c24 == 1
	return u, err
}

func (s *Store) PutUserReminder(u UserReminder) error {
	return s.write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT OR REPLACE INTO user_reminders (`+userReminderCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			u.UserID, u.DMChannelID, u.Place, u.Method, u.Asr, int(u.Prayers), u.PreMinutes, b2i(u.Ramadan), u.Suhoor, u.Adhan, u.Lang, b2i(u.Clock24))
		return err
	})
}

func (s *Store) UserReminder(userID string) (UserReminder, bool, error) {
	u, err := scanUserReminder(s.db.QueryRow(`SELECT `+userReminderCols+` FROM user_reminders WHERE user_id = ?`, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return UserReminder{}, false, nil
	}
	return u, err == nil, err
}

// UserReminders returns every member's subscription.
func (s *Store) UserReminders() ([]UserReminder, error) {
	rows, err := s.db.Query(`SELECT ` + userReminderCols + ` FROM user_reminders ORDER BY user_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UserReminder
	for rows.Next() {
		u, err := scanUserReminder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) DeleteUserReminder(userID string) (bool, error) {
	var n int64
	err := s.write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`DELETE FROM user_reminders WHERE user_id = ?`, userID)
		if err == nil {
			n, _ = res.RowsAffected()
		}
		return err
	})
	return n > 0, err
}

// ---------- timetable cache (prayer.MonthStore) ----------

func (s *Store) LoadMonth(key, month string) ([]byte, time.Time, bool) {
	var body []byte
	var at int64
	if err := s.db.QueryRow(`SELECT body, fetched_at FROM months WHERE key = ? AND month = ?`, key, month).Scan(&body, &at); err != nil {
		return nil, time.Time{}, false
	}
	return body, time.Unix(at, 0), true
}

func (s *Store) SaveMonth(key, month string, body []byte, fetched time.Time) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO months (key, month, body, fetched_at) VALUES (?, ?, ?, ?)`, key, month, body, fetched.Unix())
	return err
}

// PruneMonths drops cached months before the given one ("2026-11").
func (s *Store) PruneMonths(before string) error {
	_, err := s.db.Exec(`DELETE FROM months WHERE month < ?`, before)
	return err
}

// ---------- what was posted ----------

// MarkSent records an event as posted. It returns false when it was already recorded, by this process or by
// another one sharing the database, so nothing is posted twice.
func (s *Store) MarkSent(id string, at time.Time) (bool, error) {
	res, err := s.db.Exec(`INSERT OR IGNORE INTO sent (id, at) VALUES (?, ?)`, id, at.Unix())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// PruneSent forgets events older than t.
func (s *Store) PruneSent(t time.Time) error {
	_, err := s.db.Exec(`DELETE FROM sent WHERE at < ?`, t.Unix())
	return err
}

// Stats counts what is set up, for the health page and logs.
func (s *Store) Stats() (map[string]int, error) {
	out := map[string]int{}
	for _, t := range []string{"guilds", "reminders", "verses", "users", "user_reminders", "months"} {
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM ` + t).Scan(&n); err != nil {
			return nil, err
		}
		out[strings.TrimSuffix(t, "s")] = n
	}
	return out, nil
}
