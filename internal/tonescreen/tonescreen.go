// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Diamond Bond

// Package tonescreen is EQ Studio's screen run for the Q2's Tone Generator row. The firmware runs the
// app's binary over the screen, with the output's device and volume as arguments; this plays the
// tone the page asks for through the output and says how to quit, until the Q2 holds Back (SIGTERM)
// or the page says quit. The page talks to it through files in Q2_TMP (/tmp on the Q2).
package tonescreen

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/DiamondBond/q2-eq-studio/internal/q2"
)

const tick = 30 * time.Millisecond // the tone file is looked at this often

// run is the screen run. The goroutines share what is under mu.
type run struct {
	volume, sink string   // the firmware's volume file, and the helper's socket
	file         toneFile // read by the loop only

	mu       sync.Mutex
	target   tone // what plays now
	vol      int  // the Q2's volume, once the firmware has said it
	volKnown bool
	acc      int // wheel travel not yet a tick

	cmd    *exec.Cmd
	pipe   *os.File      // the helper's input, fed by sound
	stop   chan struct{} // closed to stop the feed
	exited chan struct{} // closed when the helper has exited
}

// Run is the screen run for args, the firmware's device and then its volume, and the exit code.
func Run(args []string) int {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "tonescreen: the output's device is the first argument")
		return 2
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(sig)
	dir := env("Q2_TMP", "/tmp")
	tonePath := filepath.Join(dir, "q2-eq-studio.tone")
	up := tonePath + ".up"
	input := filepath.Join(dir, "q2-eq-studio.input.sock")
	r := &run{file: toneFile{path: tonePath}, volume: filepath.Join(dir, "q2-eq-studio.volume"),
		sink: filepath.Join(dir, "q2sink.sock"), target: defaultTone()}

	os.Remove(input) // a stale one, from a run that ended without its clean exit
	conn, err := net.ListenPacket("unixgram", input)
	if err != nil {
		fmt.Fprintln(os.Stderr, "tonescreen:", err)
		return 1
	}
	defer func() {
		conn.Close()
		os.Remove(input)
		os.Remove(up)
	}()
	go r.listen(conn)
	q2.WriteFile(up, []byte(strconv.Itoa(os.Getpid())))
	q2.WriteFile(r.volume, []byte("?")) // the firmware answers with its volume, as a v datagram
	r.startOutput(env("Q2VIDEO", "/usr/bin/q2video"), args)
	scr := openScreen(os.Getenv("Q2_FB"))
	scr.show(message())
	r.loop(sig)
	r.stopOutput()
	scr.close()
	return 0
}

// env is the variable's value, or def when it is empty.
func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// loop looks at the tone file every tick, until a signal or quit=1.
func (r *run) loop(sig <-chan os.Signal) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-sig:
			return
		case <-t.C:
		}
		tn, quit := r.file.poll(time.Now())
		if quit {
			return
		}
		r.mu.Lock()
		r.target = tn
		r.mu.Unlock()
	}
}

// listen takes the firmware's datagrams until the socket closes: "w TRAVEL" is the wheel, "v LEVEL
// [ARG]" the volume. Keys and touches are not for this screen.
func (r *run) listen(conn net.PacketConn) {
	buf := make([]byte, 256)
	for {
		n, _, err := conn.ReadFrom(buf)
		if err != nil {
			return
		}
		f := strings.Fields(string(buf[:n]))
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "w":
			if travel, err := strconv.Atoi(f[1]); err == nil {
				r.wheel(travel)
			}
		case "v":
			if lvl, err := strconv.Atoi(f[1]); err == nil {
				r.setVolume(lvl)
			}
			if len(f) > 2 && !strings.HasPrefix(f[2], "h") { // a soft volume, on Bluetooth or USB
				if soft, err := strconv.Atoi(f[2]); err == nil {
					sendSink(r.sink, []byte{'v', byte(soft)})
				}
			}
		}
	}
}

// wheel turns the volume by the wheel's travel, as the Q2's Videos app does, and writes it. Nothing
// turns until the firmware has said the volume.
func (r *run) wheel(travel int) {
	r.mu.Lock()
	ticks := 0
	if r.volKnown {
		ticks = wheelTicks(&r.acc, travel)
	}
	if ticks == 0 {
		r.mu.Unlock()
		return
	}
	r.vol = min(max(r.vol+ticks, 0), 100)
	vol := r.vol
	r.mu.Unlock()
	q2.WriteFile(r.volume, []byte(strconv.Itoa(vol)))
}

// wheelTicks is how many volume steps a wheel's travel makes: 28 to a tick, the rest kept in acc.
func wheelTicks(acc *int, travel int) int {
	*acc -= travel
	n := *acc / 28
	*acc -= n * 28
	return n
}

// setVolume takes the level the firmware says.
func (r *run) setVolume(lvl int) {
	r.mu.Lock()
	r.vol, r.volKnown = lvl, true
	r.mu.Unlock()
}

// sendSink sends b to the helper's socket at path. Without a helper there is no soft volume to set,
// so a failure is ignored.
func sendSink(path string, b []byte) {
	if c, err := net.Dial("unixgram", path); err == nil {
		c.Write(b)
		c.Close()
	}
}
