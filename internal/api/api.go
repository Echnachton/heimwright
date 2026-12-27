// Package api serves the JSON API and the web app.
package api

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"

	"github.com/Echnachton/heimwright/internal/auth"
	"github.com/Echnachton/heimwright/internal/catalog"
	"github.com/Echnachton/heimwright/internal/playbook"
	"github.com/Echnachton/heimwright/internal/store"
)

const maxBody = 1 << 20

type server struct {
	store    *store.Store
	auth     *auth.Auth
	catalog  *catalog.Catalog
	compiler playbook.Compiler
}

// New builds the whole HTTP handler. web holds the built front end.
func New(st *store.Store, au *auth.Auth, cat *catalog.Catalog, web fs.FS) http.Handler {
	s := &server{st, au, cat, playbook.Compiler{Catalog: cat}}
	mux := http.NewServeMux()
	au.Routes(mux)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })
	mux.HandleFunc("GET /api/session", s.session)
	mux.Handle("/api/w/{ws}/", s.workspaceRoutes())
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) { fail(w, http.StatusNotFound, "Not found.") })
	mux.Handle("/", spa(web))
	return headers(http.NewCrossOriginProtection().Handler(mux))
}

func (s *server) session(w http.ResponseWriter, r *http.Request) {
	user, ok := s.user(w, r)
	if !ok {
		return
	}
	workspaces, err := s.store.Workspaces(r.Context(), user.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, Session{user, workspaces, s.catalog.Actions()})
}

func (s *server) user(w http.ResponseWriter, r *http.Request) (store.User, bool) {
	user, err := s.auth.User(r)
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusUnauthorized, "Please sign in.")
		return user, false
	}
	if err != nil {
		failErr(w, err)
		return user, false
	}
	return user, true
}

func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; "+
			"frame-ancestors 'none'; base-uri 'none'; form-action 'self' http://127.0.0.1:*")
		next.ServeHTTP(w, r)
	})
}

// spa serves built files, and index.html for the app's own routes.
func spa(web fs.FS) http.Handler {
	files := http.FileServerFS(web)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name != "" {
			if info, err := fs.Stat(web, name); err == nil && !info.IsDir() {
				if strings.HasPrefix(name, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		index, err := fs.ReadFile(web, "index.html")
		if err != nil {
			http.Error(w, "The web app isn't built. Run: make web", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(index)
	})
}

func read(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			fail(w, http.StatusRequestEntityTooLarge, "That is too large. The limit is 1 MB.")
		} else {
			fail(w, http.StatusBadRequest, "The request couldn't be read: "+err.Error())
		}
		return false
	}
	return true
}

func reply(w http.ResponseWriter, v any) { write(w, http.StatusOK, v) }

func fail(w http.ResponseWriter, status int, text string) { write(w, status, Error{text}) }

func failErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		fail(w, http.StatusNotFound, "Not found.")
	case errors.Is(err, store.ErrInvalid):
		fail(w, http.StatusBadRequest, "That name can't be used.")
	case errors.Is(err, store.ErrConflict):
		fail(w, http.StatusPreconditionFailed, "Someone else changed this first. Reload to see their version.")
	default:
		slog.Error("request failed", "err", err)
		fail(w, http.StatusInternalServerError, "Something went wrong on the server.")
	}
}

func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Warn("writing response", "err", err)
	}
}
