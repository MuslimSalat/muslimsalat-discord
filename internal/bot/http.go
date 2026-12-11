package bot

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/bwmarrin/discordgo"
)

// Reply is a handler's answer.
type Reply struct {
	Content    string
	Embeds     []*discordgo.MessageEmbed
	Files      []*discordgo.File
	Components []discordgo.MessageComponent
	Ephemeral  bool
	Update     bool // a button: change the message it is on instead of answering below it
}

func (r *Reply) data() *discordgo.InteractionResponseData {
	d := &discordgo.InteractionResponseData{Content: r.Content, Embeds: r.Embeds, Components: r.Components,
		AllowedMentions: &discordgo.MessageAllowedMentions{}} // answers never ping anyone
	if r.Ephemeral {
		d.Flags = discordgo.MessageFlagsEphemeral
	}
	return d
}

// Interactions is the HTTP endpoint Discord sends commands to (the "Interactions Endpoint URL" of the app).
// Using HTTP rather than the gateway for commands means no sharding is needed for them, however many servers
// add the bot, and a deploy can run two containers side by side.
type Interactions struct {
	Bot       *Bot
	PublicKey ed25519.PublicKey
	// Wait is how long to work on an answer before telling Discord it is coming (Discord allows 3 s).
	Wait time.Duration
}

func (h *Interactions) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	if !discordgo.VerifyInteraction(r, h.PublicKey) {
		http.Error(w, "invalid request signature", http.StatusUnauthorized)
		return
	}
	var in discordgo.Interaction
	if err := json.Unmarshal(body, &in); err != nil {
		http.Error(w, "bad interaction", http.StatusBadRequest)
		return
	}
	resp, after := h.Handle(r.Context(), &in)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	if after != nil {
		go after()
	}
}

// Handle answers one interaction: at once when the answer is ready in time, otherwise with "thinking…"; then the
// caller must run after (when it is not nil) once that first response has been sent, to edit the answer in.
func (h *Interactions) Handle(ctx context.Context, in *discordgo.Interaction) (*discordgo.InteractionResponse, func()) {
	b := h.Bot
	switch in.Type {
	case discordgo.InteractionPing:
		return &discordgo.InteractionResponse{Type: discordgo.InteractionResponsePong}, nil
	case discordgo.InteractionApplicationCommandAutocomplete:
		actx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
		defer cancel()
		return &discordgo.InteractionResponse{Type: discordgo.InteractionApplicationCommandAutocompleteResult,
			Data: &discordgo.InteractionResponseData{Choices: b.Autocomplete(actx, in)}}, nil
	case discordgo.InteractionApplicationCommand, discordgo.InteractionMessageComponent:
	default:
		return &discordgo.InteractionResponse{Type: discordgo.InteractionResponseChannelMessageWithSource,
			Data: &discordgo.InteractionResponseData{Content: "Unsupported.", Flags: discordgo.MessageFlagsEphemeral}}, nil
	}

	wait := h.Wait
	if wait == 0 {
		wait = 2200 * time.Millisecond
	}
	// the work goes on after the HTTP answer, so it must not use the request's context
	work, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	done := make(chan *Reply, 1)
	go func() {
		defer cancel()
		done <- b.safeDispatch(work, in)
	}()
	ephemeral := b.isEphemeral(in)
	var after func()
	select {
	case rep := <-done:
		if len(rep.Files) == 0 {
			t := discordgo.InteractionResponseChannelMessageWithSource
			if rep.Update {
				t = discordgo.InteractionResponseUpdateMessage
			}
			return &discordgo.InteractionResponse{Type: t, Data: rep.data()}, nil
		}
		after = func() { b.finish(in, rep) } // files go in an edit (multipart), after the deferral
	case <-time.After(wait):
		after = func() { b.finish(in, <-done) }
	}
	if in.Type == discordgo.InteractionMessageComponent {
		return &discordgo.InteractionResponse{Type: discordgo.InteractionResponseDeferredMessageUpdate}, after
	}
	d := &discordgo.InteractionResponseData{}
	if ephemeral {
		d.Flags = discordgo.MessageFlagsEphemeral
	}
	return &discordgo.InteractionResponse{Type: discordgo.InteractionResponseDeferredChannelMessageWithSource, Data: d}, after
}

// finish edits the deferred answer in.
func (b *Bot) finish(in *discordgo.Interaction, rep *Reply) {
	if b.Discord == nil {
		return
	}
	edit := &discordgo.WebhookEdit{Content: &rep.Content, Embeds: &rep.Embeds, Files: rep.Files,
		AllowedMentions: &discordgo.MessageAllowedMentions{}}
	if rep.Components != nil {
		edit.Components = &rep.Components
	}
	if _, err := b.Discord.InteractionResponseEdit(in, edit); err != nil {
		b.log().Warn("editing a deferred answer", "err", err)
	}
}

func (b *Bot) safeDispatch(ctx context.Context, in *discordgo.Interaction) (rep *Reply) {
	defer func() {
		if p := recover(); p != nil {
			b.log().Error("handler panic", "panic", p)
			rep = &Reply{Content: "Something went wrong. Please try again.", Ephemeral: true}
		}
	}()
	rep = b.Dispatch(ctx, in)
	if rep == nil {
		rep = &Reply{Content: "Something went wrong. Please try again.", Ephemeral: true}
	}
	return rep
}
