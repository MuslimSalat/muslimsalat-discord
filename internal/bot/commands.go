package bot

import (
	"strconv"

	"github.com/bwmarrin/discordgo"
)

func ptr[T any](v T) *T { return &v }

var (
	everywhere = &[]discordgo.InteractionContextType{discordgo.InteractionContextGuild, discordgo.InteractionContextBotDM, discordgo.InteractionContextPrivateChannel}
	guildOnly  = &[]discordgo.InteractionContextType{discordgo.InteractionContextGuild}
	anyInstall = &[]discordgo.ApplicationIntegrationType{discordgo.ApplicationIntegrationGuildInstall, discordgo.ApplicationIntegrationUserInstall}
	guildInst  = &[]discordgo.ApplicationIntegrationType{discordgo.ApplicationIntegrationGuildInstall}
)

func placeOpt(desc string) *discordgo.ApplicationCommandOption {
	return &discordgo.ApplicationCommandOption{Type: discordgo.ApplicationCommandOptionString, Name: "place", MaxLength: 100,
		Description: desc}
}

const placeHelp = "City (\"London\", \"Lahore, Pakistan\") or latitude,longitude. Default: yours, else the server's"

func methodOpt() *discordgo.ApplicationCommandOption {
	return &discordgo.ApplicationCommandOption{Type: discordgo.ApplicationCommandOptionString, Name: "method", Autocomplete: true,
		Description: "Leave empty to follow the local mosque's timetable (recommended)"}
}

func asrOpt() *discordgo.ApplicationCommandOption {
	return &discordgo.ApplicationCommandOption{Type: discordgo.ApplicationCommandOptionString, Name: "asr",
		Description: "Leave empty to follow the local mosque's Asr",
		Choices: []*discordgo.ApplicationCommandOptionChoice{
			{Name: "Local mosque (default)", Value: "local"},
			{Name: "Standard (Shafi'i, Maliki, Hanbali)", Value: "shafi"},
			{Name: "Hanafi", Value: "hanafi"},
		}}
}

func translationOpt(desc string) *discordgo.ApplicationCommandOption {
	return &discordgo.ApplicationCommandOption{Type: discordgo.ApplicationCommandOptionString, Name: "translation", Autocomplete: true, Description: desc}
}

func channelOpt(desc string, required bool) *discordgo.ApplicationCommandOption {
	return &discordgo.ApplicationCommandOption{Type: discordgo.ApplicationCommandOptionChannel, Name: "channel", Description: desc, Required: required,
		ChannelTypes: []discordgo.ChannelType{discordgo.ChannelTypeGuildText, discordgo.ChannelTypeGuildNews}}
}

func minutesOpt(name, desc string, values ...int) *discordgo.ApplicationCommandOption {
	o := &discordgo.ApplicationCommandOption{Type: discordgo.ApplicationCommandOptionInteger, Name: name, Description: desc}
	for _, v := range values {
		label := "Off"
		if v > 0 {
			label = strconv.Itoa(v) + " minutes"
		}
		o.Choices = append(o.Choices, &discordgo.ApplicationCommandOptionChoice{Name: label, Value: v})
	}
	return o
}

func boolOpt(name, desc string) *discordgo.ApplicationCommandOption {
	return &discordgo.ApplicationCommandOption{Type: discordgo.ApplicationCommandOptionBoolean, Name: name, Description: desc}
}

func sub(name, desc string, opts ...*discordgo.ApplicationCommandOption) *discordgo.ApplicationCommandOption {
	return &discordgo.ApplicationCommandOption{Type: discordgo.ApplicationCommandOptionSubCommand, Name: name, Description: desc, Options: opts}
}

// Commands is every slash command. They are registered in one bulk call at start-up (idempotent).
func Commands() []*discordgo.ApplicationCommand {
	manage := int64(discordgo.PermissionManageGuild)
	public := func(c *discordgo.ApplicationCommand) *discordgo.ApplicationCommand {
		c.Contexts, c.IntegrationTypes = everywhere, anyInstall
		return c
	}
	return []*discordgo.ApplicationCommand{
		public(&discordgo.ApplicationCommand{Name: "prayertimes", Description: "Today's prayer times, from the local mosque's timetable where there is one",
			Options: []*discordgo.ApplicationCommandOption{placeOpt(placeHelp),
				{Type: discordgo.ApplicationCommandOptionString, Name: "date", Description: "Another day: YYYY-MM-DD, \"tomorrow\" or \"friday\""}}}),
		public(&discordgo.ApplicationCommand{Name: "nextprayer", Description: "The next prayer and how long until it",
			Options: []*discordgo.ApplicationCommandOption{placeOpt(placeHelp)}}),
		public(&discordgo.ApplicationCommand{Name: "qibla", Description: "The Qibla direction, with a compass",
			Options: []*discordgo.ApplicationCommandOption{placeOpt(placeHelp)}}),
		public(&discordgo.ApplicationCommand{Name: "ramadan", Description: "Ramadan: start, day counter, Suhoor and Iftar times",
			Options: []*discordgo.ApplicationCommandOption{placeOpt(placeHelp)}}),
		public(&discordgo.ApplicationCommand{Name: "hijri", Description: "The Hijri date",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "date", Description: "A Gregorian date, YYYY-MM-DD (default today)"},
				placeOpt(placeHelp)}}),
		public(&discordgo.ApplicationCommand{Name: "quran", Description: "Read an ayah or a few, in Arabic with a translation",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "reference", Required: true, MaxLength: 20,
					Description: "surah:ayah, for example 2:255 or 2:255-257 (up to 10 ayahs)"},
				translationOpt("Translation (default: the server's, else your language's)"),
				boolOpt("arabic", "Show the Arabic text too (default yes)")}}),
		public(&discordgo.ApplicationCommand{Name: "tafsir", Description: "Tafsir (commentary) of an ayah, in Arabic",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "reference", Required: true, MaxLength: 10, Description: "surah:ayah, for example 2:255"},
				{Type: discordgo.ApplicationCommandOptionString, Name: "tafsir", Description: "Which tafsir (default Al-Muyassar)", Choices: tafsirChoices()}}}),
		public(&discordgo.ApplicationCommand{Name: "recite", Description: "Listen to a recitation: an ayah (as an audio file) or a whole surah",
			Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionString, Name: "reference", Required: true, MaxLength: 20,
					Description: "2:255, 2:255-257 (up to 5 ayahs), or a surah number such as 67"},
				{Type: discordgo.ApplicationCommandOptionString, Name: "reciter", Autocomplete: true, Description: "Reciter (default Mishary Alafasy)"}}}),
		public(&discordgo.ApplicationCommand{Name: "myplace", Description: "Save your own place, so your commands use it everywhere",
			Options: []*discordgo.ApplicationCommandOption{
				placeOpt("City or latitude,longitude. Leave empty to see what is saved"),
				boolOpt("forget", "Forget your saved place")}}),
		public(&discordgo.ApplicationCommand{Name: "remindme", Description: "Your own prayer reminders: a direct message at each prayer, with the adhan",
			Options: []*discordgo.ApplicationCommandOption{
				sub("on", "Get a direct message at each prayer time (run again to change any option)",
					placeOpt("Your city or latitude,longitude (default: your saved place, else this server's)"),
					&discordgo.ApplicationCommandOption{Type: discordgo.ApplicationCommandOptionString, Name: "prayers",
						Description: "\"all\" (default), or a list such as \"fajr, maghrib, isha\""},
					&discordgo.ApplicationCommandOption{Type: discordgo.ApplicationCommandOptionString, Name: "adhan",
						Description: "The adhan attached to each reminder (default: its opening, 30 seconds)",
						Choices: []*discordgo.ApplicationCommandOptionChoice{
							{Name: "Opening of the adhan (30 s)", Value: "clip"},
							{Name: "The full adhan (about 4 min)", Value: "full"},
							{Name: "No audio, just the message", Value: "off"},
						}},
					minutesOpt("before", "Also a notice this long before each prayer", 0, 5, 10, 15, 20, 30),
					boolOpt("ramadan", "In Ramadan: a Suhoor reminder, and Maghrib marked as Iftar (default on)"),
					minutesOpt("suhoor", "In Ramadan, remind this long before Imsak (default 30)", 15, 30, 45, 60),
					methodOpt(), asrOpt()),
				sub("off", "Stop your reminders"),
				sub("show", "Show your reminder settings"),
				sub("test", "Send yourself a sample reminder now"),
			}}),
		public(&discordgo.ApplicationCommand{Name: "help", Description: "What the bot can do, and how to set it up"}),
		{Name: "settings", Description: "Set up prayer times, adhan reminders and the daily verse for this server",
			DefaultMemberPermissions: &manage, Contexts: guildOnly, IntegrationTypes: guildInst,
			Options: []*discordgo.ApplicationCommandOption{
				sub("place", "The server's place: its prayer times, reminders and Qibla", required(placeOpt("City or latitude,longitude")), methodOpt(), asrOpt()),
				sub("reminders", "Post a reminder in a channel at each prayer time",
					channelOpt("Where to post", true),
					&discordgo.ApplicationCommandOption{Type: discordgo.ApplicationCommandOptionRole, Name: "role", Description: "A role to mention (optional)"},
					&discordgo.ApplicationCommandOption{Type: discordgo.ApplicationCommandOptionString, Name: "prayers",
						Description: "Which prayers: \"all\" (default), or a list such as \"fajr, maghrib, isha\" (add \"sunrise\" if wanted)"},
					minutesOpt("before", "Also a notice this long before each prayer", 0, 5, 10, 15, 20, 30),
					boolOpt("ramadan", "In Ramadan: a Suhoor reminder, and Maghrib marked as Iftar (default on)"),
					minutesOpt("suhoor", "In Ramadan, remind this long before Imsak (default 30)", 15, 30, 45, 60),
					boolOpt("kahf", "On Friday morning, a reminder to read Surah al-Kahf"),
					placeOpt("Another place for this channel only (default: the server's)"), methodOpt(), asrOpt()),
				sub("stop", "Stop the reminders in a channel", channelOpt("The channel", true)),
				sub("daily-verse", "Post an ayah every day in a channel",
					channelOpt("Where to post", true),
					&discordgo.ApplicationCommandOption{Type: discordgo.ApplicationCommandOptionInteger, Name: "hour", MinValue: ptr(0.0), MaxValue: 23,
						Description: "Hour of the day, server's local time (default 8)"},
					translationOpt("Translation (default: the server's)")),
				sub("daily-verse-off", "Stop the daily verse"),
				sub("language", "The language of reminders and answers in this server",
					&discordgo.ApplicationCommandOption{Type: discordgo.ApplicationCommandOptionString, Name: "language", Required: true, Autocomplete: true,
						Description: "A language, or \"auto\" to answer each member in their own Discord language"}),
				sub("translation", "The server's Quran translation", required(translationOpt("Translation"))),
				sub("hijri", "Adjust the Hijri date for local moon sighting",
					&discordgo.ApplicationCommandOption{Type: discordgo.ApplicationCommandOptionInteger, Name: "days", Required: true,
						Description: "Days to add (-2 to +2); 0 follows the calculated date",
						Choices:     []*discordgo.ApplicationCommandOptionChoice{{Name: "-2", Value: -2}, {Name: "-1", Value: -1}, {Name: "0", Value: 0}, {Name: "+1", Value: 1}, {Name: "+2", Value: 2}}}),
				sub("clock", "12 or 24 hour times",
					&discordgo.ApplicationCommandOption{Type: discordgo.ApplicationCommandOptionInteger, Name: "hours", Required: true, Description: "12 or 24",
						Choices: []*discordgo.ApplicationCommandOptionChoice{{Name: "12 hour (5:30 pm)", Value: 12}, {Name: "24 hour (17:30)", Value: 24}}}),
				sub("show", "Show this server's settings and reminders"),
				sub("test", "Post a sample reminder now, to check the bot may post in a channel", channelOpt("The channel", true)),
			}},
	}
}

func required(o *discordgo.ApplicationCommandOption) *discordgo.ApplicationCommandOption {
	o.Required = true
	return o
}

func tafsirChoices() []*discordgo.ApplicationCommandOptionChoice {
	return []*discordgo.ApplicationCommandOptionChoice{
		{Name: "Al-Muyassar (King Fahd Complex)", Value: "ar.muyassar"},
		{Name: "Tafsir al-Jalalayn", Value: "ar.jalalayn"},
		{Name: "Tafsir al-Baghawi", Value: "ar.baghawi"},
	}
}
