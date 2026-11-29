// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Diamond Bond

package studio

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// toneStudio is a studio whose caps are caps, its tone file in a folder of its own, and its routes.
func toneStudio(t *testing.T, caps string) (*Studio, http.Handler) {
	dir := t.TempDir()
	eq := NewBridge(dir, "eq-studio")
	eq.Wait = 10 * time.Millisecond
	os.WriteFile(eq.Caps, []byte(caps), 0o644)
	s := &Studio{EQ: eq, ToneFile: filepath.Join(dir, "q2-eq-studio.tone")}
	mux := http.NewServeMux()
	s.Routes(mux, "/", func(h http.HandlerFunc) http.HandlerFunc { return h })
	return s, mux
}

// call sends method and body to path on h and returns the answer.
func call(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rw
}

func TestToneFile(t *testing.T) {
	s, h := toneStudio(t, "pages eq screen\n")
	rw := call(h, "PUT", "/api/tone", `{"on": true, "freq": 1000, "level": -20, "side": "all", "left": -26.3, "right": null}`)
	if rw.Code != 200 || rw.Body.String() != `{"ok":true,"up":false}`+"\n" {
		t.Fatalf("PUT: %d %s", rw.Code, rw.Body)
	}
	if b, _ := os.ReadFile(s.ToneFile); string(b) != "on=1\nfreq=1000\nlevel=-20\nside=all\nleft=-26.30\nright=off\n" {
		t.Fatalf("tone file: %q", b)
	}
	if rw := call(h, "DELETE", "/api/tone", ""); rw.Code != 200 || rw.Body.String() != `{"ok":true}`+"\n" {
		t.Fatalf("DELETE: %d %s", rw.Code, rw.Body)
	}
	if b, _ := os.ReadFile(s.ToneFile); string(b) != "quit=1\n" {
		t.Fatalf("after DELETE: %q", b)
	}
}

func TestToneRefused(t *testing.T) {
	_, h := toneStudio(t, "pages eq screen\n")
	for _, body := range []string{
		`{"on":true,"freq":1000,"level":-20,"side":"X","left":null,"right":null}`,
		`{"on":true,"freq":1e999,"level":-20,"side":"all","left":null,"right":null}`,
		`not json`,
	} {
		if rw := call(h, "PUT", "/api/tone", body); rw.Code != 400 {
			t.Errorf("%s: %d", body, rw.Code)
		}
	}
	_, h = toneStudio(t, "pages eq sort\n") // no screen
	if rw := call(h, "PUT", "/api/tone", `{"on":true,"freq":1000,"level":-20,"side":"all","left":null,"right":null}`); rw.Code != 503 {
		t.Fatalf("no screen: %d", rw.Code)
	}
}

func TestToneState(t *testing.T) {
	s, h := toneStudio(t, "pages eq screen\n")
	state := func() string { return call(h, "GET", "/api/state", "").Body.String() }
	if got := state(); !strings.Contains(got, `"tone":{"q2":true,"up":false}`) {
		t.Fatalf("no run: %s", got)
	}
	os.WriteFile(s.ToneFile+".up", []byte(strconv.Itoa(os.Getpid())), 0o644)
	if got := state(); !strings.Contains(got, `"tone":{"q2":true,"up":true}`) {
		t.Fatalf("run up: %s", got)
	}
	os.WriteFile(s.ToneFile+".up", []byte("999999"), 0o644)
	if got := state(); !strings.Contains(got, `"tone":{"q2":true,"up":false}`) {
		t.Fatalf("run gone: %s", got)
	}
}
