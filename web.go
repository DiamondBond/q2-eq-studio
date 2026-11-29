// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Diamond Bond
// The sign-in follows q2-filebrowser's (github.com/group-a-study/q2-filebrowser, MIT).

package main

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/DiamondBond/q2-eq-studio/studio"
)

const (
	cookieName = "q2eq"
	csp        = studio.CSP + "; frame-ancestors 'none'"
)

// web is the page and its JSON API (the studio package) behind the key the QR code carries (or the
// PIN on the Q2's screen), kept in a cookie. A change must carry X-Q2: 1, which a page elsewhere can't send here
// without asking first, and the cookie is SameSite=Strict.
type web struct {
	a     *app
	files http.Handler

	mu      sync.Mutex
	fails   int
	lockout time.Time
}

func newWeb(a *app) http.Handler {
	w := &web{a: a, files: http.FileServer(http.FS(studio.Page))}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", w.page)
	mux.HandleFunc("POST /api/login", w.login)
	s := &studio.Studio{EQ: a.eq, Dir: a.opts.dir, Card: a.opts.card, ToneFile: a.opts.tmpFile(".tone")}
	s.Routes(mux, "/", w.api)
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		h := rw.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(rw, r)
	})
}

func reply(rw http.ResponseWriter, code int, v any) {
	rw.Header().Set("Content-Type", "application/json")
	rw.Header().Set("Cache-Control", "no-store")
	rw.WriteHeader(code)
	json.NewEncoder(rw).Encode(v)
}

func refuse(rw http.ResponseWriter, code int, msg string) {
	reply(rw, code, map[string]string{"error": msg})
}

var okReply = map[string]bool{"ok": true}

func (w *web) authed(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	return err == nil && w.isKey(c.Value)
}

func (w *web) isKey(k string) bool {
	w.a.mu.Lock()
	defer w.a.mu.Unlock()
	return subtle.ConstantTimeCompare([]byte(k), []byte(w.a.set.Key)) == 1
}

func (w *web) setCookie(rw http.ResponseWriter) {
	w.a.mu.Lock()
	key := w.a.set.Key
	w.a.mu.Unlock()
	http.SetCookie(rw, &http.Cookie{Name: cookieName, Value: key, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: 400 * 24 * 3600})
}

// page is web/, index.html at /; /?k=<key>, the QR code's address, signs the phone in.
func (w *web) page(rw http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/" {
		w.a.touch(true)
		if k := r.URL.Query().Get("k"); k != "" {
			if w.isKey(k) {
				w.setCookie(rw)
			}
			http.Redirect(rw, r, "/", http.StatusFound)
			return
		}
	}
	rw.Header().Set("Cache-Control", "no-cache")
	w.files.ServeHTTP(rw, r)
}

// login takes the Q2's PIN; ten wrong ones lock it for a minute.
func (w *web) login(rw http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Q2") != "1" {
		refuse(rw, http.StatusBadRequest, "bad request")
		return
	}
	w.a.touch(true)
	var body struct{ PIN string }
	json.NewDecoder(http.MaxBytesReader(rw, r.Body, 1024)).Decode(&body)
	w.a.mu.Lock()
	pin := w.a.set.PIN
	w.a.mu.Unlock()
	w.mu.Lock()
	locked := time.Now().Before(w.lockout)
	good := !locked && subtle.ConstantTimeCompare([]byte(strings.TrimSpace(body.PIN)), []byte(pin)) == 1
	if good {
		w.fails = 0
	} else if !locked {
		if w.fails++; w.fails >= 10 {
			w.fails, w.lockout = 0, time.Now().Add(time.Minute)
		}
	}
	w.mu.Unlock()
	switch {
	case locked:
		refuse(rw, http.StatusTooManyRequests, "Too many tries. Wait a minute.")
	case !good:
		refuse(rw, http.StatusForbidden, "That's not the PIN on the Q2's screen.")
	default:
		w.setCookie(rw)
		reply(rw, http.StatusOK, okReply)
	}
}

// api is h for a signed-in phone; a change without X-Q2: 1 is refused.
func (w *web) api(h http.HandlerFunc) http.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-Q2") != "1" {
			refuse(rw, http.StatusBadRequest, "bad request")
			return
		}
		if !w.authed(r) {
			refuse(rw, http.StatusUnauthorized, "sign in")
			return
		}
		w.a.touch(true)
		h(rw, r)
	}
}
