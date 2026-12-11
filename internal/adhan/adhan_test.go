package adhan

import (
	"bytes"
	"testing"
)

// synth builds an MP3-like stream: an ID3 tag, an Info header frame, then n 128 kbps / 44.1 kHz frames.
func synth(n int) []byte {
	var b bytes.Buffer
	b.Write([]byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, 10})
	b.Write(make([]byte, 10))
	frame := func(info bool) {
		f := make([]byte, 417) // 144*128000/44100 = 417 bytes, no padding
		f[0], f[1], f[2], f[3] = 0xFF, 0xFB, 0x90, 0x64
		if info {
			copy(f[36:], "Info")
		}
		b.Write(f)
	}
	frame(true)
	for i := 0; i < n; i++ {
		frame(false)
	}
	return b.Bytes()
}

func TestClip(t *testing.T) {
	b := synth(2000) // about 52 s
	c, err := Clip(b, 30)
	if err != nil {
		t.Fatal(err)
	}
	if c[0] != 0xFF || bytes.Contains(c, []byte("Info")) || bytes.HasPrefix(c, []byte("ID3")) {
		t.Error("the clip must start at the first audio frame, without the tag or the header frame")
	}
	frames := len(c) / 417
	if len(c)%417 != 0 || frames < 1148 || frames > 1150 { // 30 s / (1152/44100 s) = 1148.4
		t.Errorf("clip has %d bytes (%d frames)", len(c), frames)
	}
	short := synth(100)
	if c, _ := Clip(short, 30); len(c) != 100*417 {
		t.Errorf("a recording shorter than the clip is kept whole, got %d", len(c))
	}
	if _, err := Clip([]byte("not an mp3 at all"), 30); err == nil {
		t.Error("garbage accepted")
	}
}

func TestFajrFallsBack(t *testing.T) {
	var s Set
	std := &Recording{URL: StandardURL}
	s.Put(std, nil)
	if s.For("fajr") != std || s.For("isha") != std {
		t.Error("without Fajr's own recording, Fajr uses the standard adhan")
	}
	fajr := &Recording{URL: FajrURL}
	s.Put(std, fajr)
	if s.For("fajr") != fajr || s.For("dhuhr") != std {
		t.Error("Fajr has its own recording")
	}
}
