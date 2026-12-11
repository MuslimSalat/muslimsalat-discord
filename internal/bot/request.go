package bot

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/bwmarrin/discordgo"

	"github.com/MuslimSalat/muslimsalat-discord/internal/i18n"
	"github.com/MuslimSalat/muslimsalat-discord/internal/prayer"
	"github.com/MuslimSalat/muslimsalat-discord/internal/store"
)

// req is one command, with its options and the server's settings read once.
type req struct {
	in     *discordgo.Interaction
	name   string
	sub    string
	opts   map[string]*discordgo.ApplicationCommandInteractionDataOption
	data   discordgo.ApplicationCommandInteractionData
	guild  store.Guild
	lang   *i18n.Lang
	userID string
}

func (b *Bot) newReq(in *discordgo.Interaction) (*req, error) {
	r := &req{in: in, opts: map[string]*discordgo.ApplicationCommandInteractionDataOption{}}
	if in.Member != nil && in.Member.User != nil {
		r.userID = in.Member.User.ID
	} else if in.User != nil {
		r.userID = in.User.ID
	}
	if in.GuildID != "" && b.Store != nil {
		g, err := b.Store.Guild(in.GuildID)
		if err != nil {
			return nil, err
		}
		r.guild = g
	}
	code := r.guild.Lang
	if code == "" {
		code = i18n.FromDiscord(string(in.Locale))
	}
	r.lang = i18n.Get(code)
	if in.Type == discordgo.InteractionApplicationCommand || in.Type == discordgo.InteractionApplicationCommandAutocomplete {
		r.data = in.ApplicationCommandData()
		r.name = r.data.Name
		opts := r.data.Options
		if len(opts) == 1 && opts[0].Type == discordgo.ApplicationCommandOptionSubCommand {
			r.sub = opts[0].Name
			opts = opts[0].Options
		}
		for _, o := range opts {
			r.opts[o.Name] = o
		}
	}
	return r, nil
}

func (r *req) str(name string) string {
	if o, ok := r.opts[name]; ok {
		if s, ok := o.Value.(string); ok {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func (r *req) has(name string) bool { _, ok := r.opts[name]; return ok }

func (r *req) integer(name string, def int) int {
	if o, ok := r.opts[name]; ok {
		if f, ok := o.Value.(float64); ok {
			return int(f)
		}
	}
	return def
}

func (r *req) boolean(name string, def bool) bool {
	if o, ok := r.opts[name]; ok {
		if v, ok := o.Value.(bool); ok {
			return v
		}
	}
	return def
}

// id is the snowflake of a channel or role option.
func (r *req) id(name string) string {
	if o, ok := r.opts[name]; ok {
		if s, ok := o.Value.(string); ok {
			return s
		}
	}
	return ""
}

// focused is the option being typed, for autocomplete.
func (r *req) focused() (*discordgo.ApplicationCommandInteractionDataOption, bool) {
	for _, o := range r.opts {
		if o.Focused {
			return o, true
		}
	}
	return nil, false
}

// userError is shown to the member as it is.
type userError struct{ msg string }

func (e *userError) Error() string { return e.msg }

func uerr(format string, a ...any) error { return &userError{msg: fmt.Sprintf(format, a...)} }

var errNoPlace = &userError{msg: "No place is set. Add `place:` (a city, or latitude,longitude), save yours with `/myplace`, " +
	"or ask an admin to set the server's with `/settings place`."}

// placeFor picks the timetable for a command: the place typed (with the local mosque's timetable), else the
// member's saved place, else the server's place with the method or Asr its admins chose. The server's Hijri
// adjustment applies only to the server's own place.
func (b *Bot) placeFor(r *req) (prayer.Key, bool, error) {
	if p := r.str("place"); p != "" {
		c, err := prayer.CleanPlace(p)
		if err != nil {
			return prayer.Key{}, false, uerr("%s", err.Error())
		}
		return prayer.Key{Place: c}, false, nil
	}
	if r.userID != "" && b.Store != nil {
		if p, err := b.Store.UserPlace(r.userID); err == nil && p != "" {
			return prayer.Key{Place: p}, false, nil
		}
	}
	if r.guild.Place != "" {
		return prayer.Key{Place: r.guild.Place, Method: r.guild.Method, Asr: r.guild.Asr}, true, nil
	}
	return prayer.Key{}, false, errNoPlace
}

// friendly turns an error into words for the member.
func friendly(err error) string {
	var ue *userError
	var nf *prayer.PlaceNotFound
	switch {
	case errors.As(err, &ue):
		return ue.msg
	case errors.As(err, &nf):
		return nf.Error()
	case errors.Is(err, context.DeadlineExceeded):
		return "That took too long. Please try again in a minute."
	}
	msg := err.Error()
	if strings.Contains(msg, "API") {
		return msg
	}
	return "Something went wrong: " + msg
}

func errorReply(err error) *Reply {
	return &Reply{Content: "⚠️ " + friendly(err), Ephemeral: true}
}
