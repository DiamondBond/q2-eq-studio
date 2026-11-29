// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Diamond Bond

package tonescreen

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	rate        = 44100            // frames a second, S16_LE stereo: what q2video takes
	chunk       = 441              // frames, 10 ms: one write to the helper
	setPipeSize = 1031             // F_SETPIPE_SZ, Linux's
	staleAfter  = 20 * time.Second // the page rewrites the tone file every 2 s while it plays
)

// tone is what the tone file asks for: whether it plays, its freq (Hz), level (dBFS) and side, and
// each side's linear gain, 0 when silent.
type tone struct {
	on          bool
	freq, level float64
	side        string
	gain        [2]float64
}

func defaultTone() tone { return tone{freq: 1000, level: -20, side: "all"} }

// sine is a turn of a sine in 4096 steps, one more for the interpolation past the last, at 2^30.
var sine = func() (t [4097]int32) {
	for i := range t {
		t[i] = int32(math.Round(math.Sin(2*math.Pi*float64(i)/4096) * (1 << 30)))
	}
	return
}()

// synth fills buf with a chunk of the tone: a sine at freq from phase, each side's gain ramping from
// gain to target across the chunk, so a change makes no click. It returns the phase and the gains to
// go on from. A sample is integer work alone, the sine read from the table between two steps, as the
// Q2's floats are soft: a sin a sample would take a good part of its CPU.
func synth(buf []byte, phase, freq float64, gain, target [2]float64) (float64, [2]float64) {
	const turn = 1 << 32
	p := uint32(math.Mod(phase/(2*math.Pi), 1) * turn)
	inc := uint32(freq / rate * turn)
	var from, to [2]int64 // the gains at 2^16
	for c := range from {
		from[c], to[c] = int64(gain[c]*65536+0.5), int64(target[c]*65536+0.5)
	}
	for i := int64(0); i < chunk; i++ {
		k, frac := p>>20, int64(p>>4&0xffff)
		s := int64(sine[k]) + (int64(sine[k+1]-sine[k])*frac)>>16 // at 2^30
		for c := 0; c < 2; c++ {
			g := from[c] + (to[c]-from[c])*(i+1)/chunk
			v := (s*g>>16*32767 + 1<<29) >> 30
			binary.LittleEndian.PutUint16(buf[4*i+2*int64(c):], uint16(int16(v)))
		}
		p += inc
	}
	return float64(p) / turn * 2 * math.Pi, target
}

// toneFile is the page's tone file, read when it changed.
type toneFile struct {
	path   string
	mod    time.Time // the mtime it was last read at; zero when it's missing
	size   int64
	polled bool // whether poll has run: a quit at the first poll is an earlier run's, not this one's
	t      tone
	quit   bool
}

// poll is the tone now, with whether the file says quit=1. A missing file, or one written more than
// staleAfter ago, is silent.
func (f *toneFile) poll(now time.Time) (tone, bool) {
	fi, err := os.Stat(f.path)
	switch {
	case err != nil:
		f.t, f.quit, f.mod = defaultTone(), false, time.Time{}
	case !fi.ModTime().Equal(f.mod) || fi.Size() != f.size:
		b, _ := os.ReadFile(f.path)
		f.t, f.quit = parseTone(string(b))
		f.mod, f.size = fi.ModTime(), fi.Size()
	}
	if !f.polled {
		f.polled, f.quit = true, false
	}
	t := f.t
	if f.mod.IsZero() || now.Sub(f.mod) > staleAfter {
		t.on, t.gain = false, [2]float64{}
	}
	return t, f.quit
}

// parseTone reads the tone file's key=value lines. A key left out, or not a number, keeps its
// default; a side with no left= or right= is silent.
func parseTone(s string) (tone, bool) {
	t, quit := defaultTone(), false
	for _, line := range strings.Split(s, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "on":
			t.on = v == "1"
		case "freq":
			t.freq = number(v, 20, 20000, t.freq)
		case "level":
			t.level = number(v, -60, 0, t.level)
		case "side":
			if v == "all" || v == "L" || v == "R" {
				t.side = v
			}
		case "left":
			t.gain[0] = dbGain(v)
		case "right":
			t.gain[1] = dbGain(v)
		case "quit":
			quit = v == "1"
		}
	}
	if !t.on {
		t.gain = [2]float64{}
	}
	return t, quit
}

// number is v kept within [lo, hi], or def when v isn't a number.
func number(v string, lo, hi, def float64) float64 {
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(f) {
		return def
	}
	return math.Max(lo, math.Min(hi, f))
}

// dbGain is a level in dB as a linear gain, from -120 dB to 0; 0 for off or anything not a number.
func dbGain(v string) float64 {
	db, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(db) {
		return 0
	}
	return math.Pow(10, math.Max(-120, math.Min(0, db))/20)
}

// startOutput runs q2video on the output and starts the feed.
func (r *run) startOutput(video string, args []string) {
	r.stop, r.exited = make(chan struct{}), make(chan struct{})
	vol := "h" // no volume from the firmware: the jack, with no soft gain
	if len(args) > 1 {
		vol = args[1]
	}
	pr, pw, err := os.Pipe()
	if err == nil {
		r.cmd = exec.Command(video, "-s", args[0], vol)
		r.cmd.Stdin = pr
		err = r.cmd.Start()
		pr.Close()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "tonescreen:", err)
		pw.Close()
		close(r.exited)
		return
	}
	// A short pipe: a chunk waits for the helper to take it, so the sound is 10 ms behind, not more.
	raw, _ := pw.SyscallConn()
	raw.Control(func(fd uintptr) { syscall.Syscall(syscall.SYS_FCNTL, fd, setPipeSize, 4096) })
	r.pipe = pw
	go func() {
		r.cmd.Wait()
		close(r.exited)
	}()
	go r.sound()
}

// sound feeds the output a chunk each 10 ms, the blocking write pacing it, until stop closes or the
// output does. Then it closes the helper's input, which plays on and exits.
func (r *run) sound() {
	defer r.pipe.Close()
	buf := make([]byte, chunk*4)
	var phase float64
	var gain [2]float64
	for {
		select {
		case <-r.stop:
			return
		default:
		}
		r.mu.Lock()
		freq, target := r.target.freq, r.target.gain
		r.mu.Unlock()
		phase, gain = synth(buf, phase, freq, gain, target)
		if _, err := r.pipe.Write(buf); err != nil {
			return
		}
	}
}

// stopOutput ends the sound: the helper plays what's left and exits, or after a second it is killed.
func (r *run) stopOutput() {
	close(r.stop)
	select {
	case <-r.exited:
	case <-time.After(time.Second):
		r.cmd.Process.Kill()
		<-r.exited
	}
}
