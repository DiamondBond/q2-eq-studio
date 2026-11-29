// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Diamond Bond

package tonescreen

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DiamondBond/q2-eq-studio/internal/q2"
)

// sample is frame i's channel c in buf, as S16_LE.
func sample(buf []byte, i, c int) int16 {
	return int16(binary.LittleEndian.Uint16(buf[4*i+2*c:]))
}

func TestSynthKeepsPhase(t *testing.T) {
	buf := make([]byte, chunk*4)
	both := [2]float64{0.5, 0.5}
	const amp = 32767 * 0.5
	var phase float64
	var prev int16
	prevFreq := 0.0
	for _, freq := range []float64{1000, 5000, 20000, 63, 1000} {
		phase, _ = synth(buf, phase, freq, both, both)
		// A sample moves at most one step of the tone (and one for rounding), and a change of freq
		// starts from the phase the last chunk left, so it jumps no more than a step of the old freq.
		if d := math.Abs(float64(sample(buf, 0, 0)) - float64(prev)); d > amp*2*math.Pi*prevFreq/rate+1 {
			t.Fatalf("jump into %v Hz: %v", freq, d)
		}
		for i := 1; i < chunk; i++ {
			if d := math.Abs(float64(sample(buf, i, 0)) - float64(sample(buf, i-1, 0))); d > amp*2*math.Pi*freq/rate+1 {
				t.Fatalf("jump at %d in %v Hz: %v", i, freq, d)
			}
		}
		prev, prevFreq = sample(buf, chunk-1, 0), freq
	}
}

func TestSynthOff(t *testing.T) {
	buf := make([]byte, chunk*4)
	phase, gain := synth(buf, 0, 1000, [2]float64{0.5, 0.5}, [2]float64{}) // ramps down to silence
	if gain != [2]float64{} {
		t.Fatalf("gain after the ramp: %v", gain)
	}
	synth(buf, phase, 1000, gain, [2]float64{})
	for i, b := range buf {
		if b != 0 {
			t.Fatalf("byte %d of a silent chunk is %d", i, b)
		}
	}
}

func TestSynthRange(t *testing.T) {
	buf := make([]byte, chunk*4)
	on := [2]float64{1, 1}
	var phase float64
	var gain [2]float64
	for k := 0; k < 50; k++ {
		phase, gain = synth(buf, phase, 20+float64(k)*397, gain, on)
		for i := 0; i < chunk; i++ {
			for c := 0; c < 2; c++ {
				if v := sample(buf, i, c); v < -32767 || v > 32767 {
					t.Fatalf("sample %d is %d", i, v)
				}
			}
		}
	}
}

func TestToneFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "q2-eq-studio.tone")
	q2.WriteFile(path, []byte("on=1\nfreq=440\nlevel=-12\nside=L\nleft=-12.00\nright=off\n"))
	f := &toneFile{path: path}
	tn, quit := f.poll(time.Now())
	if !tn.on || tn.freq != 440 || tn.side != "L" || tn.gain[0] == 0 || tn.gain[1] != 0 || quit {
		t.Fatalf("fresh: %+v %v", tn, quit)
	}
	old := time.Now().Add(-30 * time.Second) // a page that went away
	os.Chtimes(path, old, old)
	if tn, _ := f.poll(time.Now()); tn.on || tn.gain != [2]float64{} {
		t.Fatalf("stale: %+v", tn)
	}
	q2.WriteFile(path, []byte("quit=1\n"))
	if _, quit := f.poll(time.Now()); !quit {
		t.Fatal("quit=1 not seen")
	}
	// A quit already there when a run starts is an earlier run's, not this one's.
	if _, quit := (&toneFile{path: path}).poll(time.Now()); quit {
		t.Fatal("an earlier run's quit ended this one")
	}
	os.Remove(path)
	if tn, _ := f.poll(time.Now()); tn.on {
		t.Fatal("missing file is playing")
	}
}

func TestWheelTicks(t *testing.T) {
	acc := 0
	for _, c := range []struct{ travel, ticks, acc int }{
		{28, -1, 0}, {-28, 1, 0}, {20, 0, -20}, {8, -1, 0}, {200, -7, -4}, {-4, 0, 0},
	} {
		if n := wheelTicks(&acc, c.travel); n != c.ticks || acc != c.acc {
			t.Fatalf("travel %d: %d ticks, acc %d; want %d, %d", c.travel, n, acc, c.ticks, c.acc)
		}
	}
}

// The message is drawn as the Q2 is seen, and turned for its portrait panel: the view's top left is
// the panel's top right.
func TestMessage(t *testing.T) {
	file := filepath.Join(t.TempDir(), "frame.png")
	img := message()
	openScreen(file).show(img)
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if im, err := png.Decode(f); err != nil || im.Bounds() != image.Rect(0, 0, viewW, viewH) {
		t.Fatalf("%v, bounds %v", err, im.Bounds())
	}
	lit := func(x, y int) bool { r, g, b, _ := img.At(x, y).RGBA(); return r|g|b != 0 }
	top, bottom := viewH, 0
	for y := 0; y < viewH; y++ {
		for x := 0; x < viewW; x++ {
			if lit(x, y) {
				top, bottom = min(top, y), max(bottom, y)
			}
		}
	}
	if mid := (top + bottom) / 2; mid < viewH/2-3 || mid > viewH/2+3 {
		t.Fatalf("the message is in rows %d to %d", top, bottom)
	}

	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	fb := &framebuffer{mem: make([]byte, 2*pageH*4*pageW), line: 4 * pageW, info: make([]byte, 160)}
	fb.show(img)
	if px := fb.mem[4*(pageW-1):][:4]; !bytes.Equal(px, []byte{0, 0, 255, 0}) {
		t.Fatalf("the view's top left is %v on the panel's top right", px)
	}
}

// waitFor waits for path to exist, or fails the test after five seconds.
func waitFor(t *testing.T, path string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return
		}
	}
	t.Fatalf("%s never appeared", path)
}

// TestRunPlaysUntilQuit runs the screen with a stand-in helper that keeps the PCM it is sent, and a
// PNG for the screen; quit=1 ends it, with the output's end and the files gone.
func TestRunPlaysUntilQuit(t *testing.T) {
	dir := t.TempDir()
	pcm, frame := filepath.Join(dir, "pcm"), filepath.Join(dir, "frame.png")
	helper := filepath.Join(dir, "q2video")
	os.WriteFile(helper, []byte("#!/bin/sh\ncat > \"$OUT\"\n"), 0o755)
	t.Setenv("Q2_TMP", dir)
	t.Setenv("Q2VIDEO", helper)
	t.Setenv("Q2_FB", frame)
	t.Setenv("OUT", pcm)
	tone := filepath.Join(dir, "q2-eq-studio.tone")
	done := make(chan int, 1)
	go func() { done <- Run([]string{"plughw:0,0"}) }()
	waitFor(t, frame) // the screen is drawn, so the loop is about to read the tone file
	q2.WriteFile(tone, []byte("on=1\nfreq=1000\nlevel=-20\nside=all\nleft=-26.30\nright=-26.30\n"))
	time.Sleep(300 * time.Millisecond)
	q2.WriteFile(tone, []byte("quit=1\n"))
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run didn't end on quit=1")
	}
	if b, _ := os.ReadFile(pcm); bytes.Count(b, []byte{0}) == len(b) {
		t.Fatal("the helper got only silence")
	}
	if _, err := os.Stat(tone + ".up"); !os.IsNotExist(err) {
		t.Fatalf("up file left: %v", err)
	}
}

// The table's sine is within a 16-bit step of math.Sin, across chunks and a change of frequency.
func TestSynthAccurate(t *testing.T) {
	buf := make([]byte, chunk*4)
	phase, gain, want := 0.0, [2]float64{0.5, 0.5}, 0.0
	for k, freq := range []float64{1000, 1000, 13.7, 19999} {
		phase, gain = synth(buf, phase, freq, gain, gain)
		for i := 0; i < chunk; i++ {
			got := float64(int16(binary.LittleEndian.Uint16(buf[4*i:])))
			if exact := 32767 * 0.5 * math.Sin(want); math.Abs(got-exact) > 1 {
				t.Fatalf("chunk %d sample %d: %v, want %.2f", k, i, got, exact)
			}
			want += 2 * math.Pi * freq / rate
		}
	}
}
