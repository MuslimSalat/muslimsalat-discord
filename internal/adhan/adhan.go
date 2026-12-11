// Package adhan keeps the adhan recordings that personal reminders attach. They are fetched from
// muslimsalat.com at start-up (not stored in this repository) and kept in memory: the full recording, and a
// short clip of its opening, cut at an MP3 frame boundary so it plays everywhere.
package adhan

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// URLs of the recordings. Fajr has its own, with "as-salatu khayrun min an-nawm" (apps/SPEC.md section 3).
const (
	StandardURL = "https://muslimsalat.com/static/adhan.mp3"
	FajrURL     = "https://muslimsalat.com/static/adhan-fajr.mp3"
)

// ClipSeconds is the length of the clip attached by default.
const ClipSeconds = 30

// Recording is one adhan, full and as a clip.
type Recording struct {
	URL  string
	Full []byte
	Clip []byte
}

// Set holds the standard adhan and Fajr's. Fajr falls back to the standard one until its file is online.
type Set struct {
	mu       sync.RWMutex
	standard *Recording
	fajr     *Recording
}

// For returns the recording for a prayer, or nil when none could be loaded.
func (s *Set) For(prayer string) *Recording {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if prayer == "fajr" && s.fajr != nil {
		return s.fajr
	}
	return s.standard
}

// Load fetches both recordings. A missing Fajr recording is not an error.
func (s *Set) Load(ctx context.Context, client *http.Client) error {
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	std, err := fetch(ctx, client, StandardURL)
	if err != nil {
		return err
	}
	fajr, ferr := fetch(ctx, client, FajrURL)
	s.mu.Lock()
	s.standard = std
	if ferr == nil {
		s.fajr = fajr
	}
	s.mu.Unlock()
	return nil
}

// Set stores recordings directly (tests).
func (s *Set) Put(standard, fajr *Recording) {
	s.mu.Lock()
	s.standard, s.fajr = standard, fajr
	s.mu.Unlock()
}

func fetch(ctx context.Context, client *http.Client, url string) (*Recording, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "audio") {
		return nil, fmt.Errorf("%s: not an audio file (%d %s)", url, resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 9<<20))
	if err != nil {
		return nil, err
	}
	clip, err := Clip(b, ClipSeconds)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", url, err)
	}
	return &Recording{URL: url, Full: b, Clip: clip}, nil
}

var bitrates = map[byte][16]int{ // kbps: 1 = MPEG-1 Layer III, 2 = MPEG-2/2.5 Layer III
	1: {0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0},
	2: {0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0},
}

var sampleRates = map[byte][3]int{3: {44100, 48000, 32000}, 2: {22050, 24000, 16000}, 0: {11025, 12000, 8000}}

type frame struct {
	length  int     // bytes
	seconds float64 // playing time
}

// frameAt reads an MPEG Layer III frame header at b[i].
func frameAt(b []byte, i int) (frame, bool) {
	if i+4 > len(b) || b[i] != 0xFF || b[i+1]&0xE0 != 0xE0 {
		return frame{}, false
	}
	ver := (b[i+1] >> 3) & 3   // 3 = MPEG-1, 2 = MPEG-2, 0 = MPEG-2.5
	layer := (b[i+1] >> 1) & 3 // 1 = Layer III
	bri := b[i+2] >> 4
	sri := (b[i+2] >> 2) & 3
	pad := int((b[i+2] >> 1) & 1)
	if ver == 1 || layer != 1 || bri == 0 || bri == 15 || sri == 3 {
		return frame{}, false
	}
	table, samples, coef := byte(2), 576, 72
	if ver == 3 {
		table, samples, coef = 1, 1152, 144
	}
	kbps := bitrates[table][bri]
	rate := sampleRates[ver][sri]
	n := coef*kbps*1000/rate + pad
	if n < 4 {
		return frame{}, false
	}
	return frame{length: n, seconds: float64(samples) / float64(rate)}, true
}

// isInfo says whether the frame at b[i] is a Xing/Info/VBRI header frame, which states the whole file's length
// and so must not be kept in a clip.
func isInfo(b []byte, i int, f frame) bool {
	end := i + f.length
	if end > len(b) {
		end = len(b)
	}
	head := string(b[i:end])
	return strings.Contains(head, "Xing") || strings.Contains(head, "Info") || strings.Contains(head, "VBRI")
}

// Clip returns the first seconds of an MP3, frame by frame: without the ID3 tag and without the header frame
// that states the full length, so players show the clip's own length.
func Clip(b []byte, seconds int) ([]byte, error) {
	start := 0
	if len(b) > 10 && string(b[:3]) == "ID3" {
		size := int(b[6]&0x7F)<<21 | int(b[7]&0x7F)<<14 | int(b[8]&0x7F)<<7 | int(b[9]&0x7F)
		start = 10 + size
	}
	for start < len(b) {
		if _, ok := frameAt(b, start); ok {
			break
		}
		start++
	}
	f, ok := frameAt(b, start)
	if !ok {
		return nil, errors.New("no MP3 frame found")
	}
	if isInfo(b, start, f) {
		start += f.length
	}
	pos, played := start, 0.0
	for played < float64(seconds) {
		f, ok := frameAt(b, pos)
		if !ok || pos+f.length > len(b) {
			break
		}
		pos += f.length
		played += f.seconds
	}
	if pos == start {
		return nil, errors.New("no MP3 frames after the header")
	}
	return b[start:pos], nil
}
