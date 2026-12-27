// Package auth handles sign-in through an OIDC provider, web sessions, and
// tokens for the desktop app.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/Echnachton/heimwright/internal/store"
)

const (
	sessionCookie = "heimwright_session"
	loginCookie   = "heimwright_login"
	webTTL        = 30 * 24 * time.Hour
	desktopTTL    = 90 * 24 * time.Hour
	loginTTL      = 10 * time.Minute
	codeTTL       = time.Minute
)

// Config describes the OIDC provider and who may sign up.
type Config struct {
	PublicURL    string // where browsers reach this server, without a trailing slash
	Issuer       string
	ClientID     string
	ClientSecret string
	Signups      string   // open, allowlist or closed
	Allowlist    []string // email addresses
}

// Auth serves the /auth/ routes and identifies the user behind a request.
type Auth struct {
	cfg      Config
	store    *store.Store
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
	secure   bool

	mu    sync.Mutex
	codes map[string]desktopCode
}

type desktopCode struct {
	userID, challenge string
	expires           time.Time
}

// New contacts the provider to read its configuration.
func New(ctx context.Context, cfg Config, st *store.Store) (*Auth, error) {
	if !slices.Contains([]string{"open", "allowlist", "closed"}, cfg.Signups) {
		return nil, fmt.Errorf("signups must be open, allowlist or closed, not %q", cfg.Signups)
	}
	provider, err := oidc.NewProvider(ctx, cfg.Issuer)
	if err != nil {
		return nil, fmt.Errorf("reading OIDC provider: %w", err)
	}
	return &Auth{
		cfg: cfg, store: st, codes: map[string]desktopCode{},
		secure:   strings.HasPrefix(cfg.PublicURL, "https://"),
		verifier: provider.Verifier(&oidc.Config{ClientID: cfg.ClientID}),
		oauth: oauth2.Config{
			ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, Endpoint: provider.Endpoint(),
			RedirectURL: cfg.PublicURL + "/auth/callback", Scopes: []string{oidc.ScopeOpenID, "profile", "email"},
		},
	}, nil
}

// Routes adds the sign-in endpoints to mux.
func (a *Auth) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /auth/login", a.login)
	mux.HandleFunc("GET /auth/callback", a.callback)
	mux.HandleFunc("POST /auth/logout", a.logout)
	mux.HandleFunc("GET /auth/desktop", a.desktopConfirm)
	mux.HandleFunc("POST /auth/desktop", a.desktopApprove)
	mux.HandleFunc("POST /auth/desktop/token", a.desktopToken)
	mux.HandleFunc("POST /auth/desktop/logout", a.desktopLogout)
}

// User identifies the caller from a desktop bearer token or a web cookie.
func (a *Auth) User(r *http.Request) (store.User, error) {
	if token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return a.store.SessionUser(r.Context(), token, store.Desktop)
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return store.User{}, store.ErrNotFound
	}
	return a.store.SessionUser(r.Context(), c.Value, store.Web)
}

// loginState survives the trip to the provider in a short-lived cookie.
type loginState struct{ State, Nonce, Verifier, Next string }

func (a *Auth) login(w http.ResponseWriter, r *http.Request) {
	st := loginState{rand.Text(), rand.Text(), oauth2.GenerateVerifier(), localPath(r.FormValue("next"))}
	data, err := json.Marshal(st)
	if err != nil {
		a.fail(w, err)
		return
	}
	a.setCookie(w, loginCookie, base64.RawURLEncoding.EncodeToString(data), loginTTL)
	http.Redirect(w, r, a.oauth.AuthCodeURL(st.State, oidc.Nonce(st.Nonce), oauth2.S256ChallengeOption(st.Verifier)), http.StatusFound)
}

func (a *Auth) callback(w http.ResponseWriter, r *http.Request) {
	var st loginState
	if c, err := r.Cookie(loginCookie); err == nil {
		if data, err := base64.RawURLEncoding.DecodeString(c.Value); err == nil {
			_ = json.Unmarshal(data, &st) // an empty state is refused below
		}
	}
	a.setCookie(w, loginCookie, "", -1)
	if st.State == "" || !same(st.State, r.FormValue("state")) {
		message(w, http.StatusBadRequest, "This sign-in link has expired. Please sign in again.")
		return
	}
	if r.FormValue("error") != "" {
		message(w, http.StatusForbidden, "The sign-in provider refused the request.")
		return
	}
	token, err := a.oauth.Exchange(r.Context(), r.FormValue("code"), oauth2.VerifierOption(st.Verifier))
	if err != nil {
		a.fail(w, err)
		return
	}
	raw, _ := token.Extra("id_token").(string)
	id, err := a.verifier.Verify(r.Context(), raw)
	if err != nil {
		a.fail(w, err)
		return
	}
	if !same(id.Nonce, st.Nonce) {
		a.fail(w, errors.New("nonce mismatch"))
		return
	}
	var claims struct {
		Name     string `json:"name"`
		Email    string `json:"email"`
		Verified bool   `json:"email_verified"`
	}
	if err := id.Claims(&claims); err != nil {
		a.fail(w, err)
		return
	}

	user, err := a.store.UserByIdentity(r.Context(), id.Issuer, id.Subject)
	if errors.Is(err, store.ErrNotFound) {
		if !a.maySignUp(claims.Email, claims.Verified) {
			message(w, http.StatusForbidden, "This server isn't accepting new accounts. Ask its administrator for access.")
			return
		}
		name := claims.Name
		if name == "" {
			name = claims.Email
		}
		if name == "" {
			name = "User"
		}
		user, err = a.store.CreateUser(r.Context(), id.Issuer, id.Subject, name, claims.Email)
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	session, err := a.store.NewSession(r.Context(), user.ID, store.Web, webTTL)
	if err != nil {
		a.fail(w, err)
		return
	}
	a.setCookie(w, sessionCookie, session, webTTL)
	http.Redirect(w, r, st.Next, http.StatusFound)
}

func (a *Auth) maySignUp(email string, verified bool) bool {
	switch a.cfg.Signups {
	case "open":
		return true
	case "allowlist":
		return verified && slices.ContainsFunc(a.cfg.Allowlist, func(e string) bool { return strings.EqualFold(e, email) })
	}
	return false
}

func (a *Auth) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := a.store.EndSession(r.Context(), c.Value); err != nil {
			a.fail(w, err)
			return
		}
	}
	a.setCookie(w, sessionCookie, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

// Desktop sign-in: the app opens /auth/desktop in the browser. After the user
// approves, the browser is sent to the app's loopback port with a one-time
// code, which only the app can redeem because it holds the PKCE verifier.

type desktopRequest struct {
	Port             int
	State, Challenge string
}

func readDesktopRequest(r *http.Request) (desktopRequest, bool) {
	port, err := strconv.Atoi(r.FormValue("port"))
	q := desktopRequest{port, r.FormValue("state"), r.FormValue("challenge")}
	return q, err == nil && port >= 1024 && port <= 65535 && len(q.State) >= 16 && len(q.State) <= 128 && len(q.Challenge) == 43
}

func (a *Auth) webUser(r *http.Request) (store.User, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return store.User{}, store.ErrNotFound
	}
	return a.store.SessionUser(r.Context(), c.Value, store.Web)
}

func (a *Auth) desktopConfirm(w http.ResponseWriter, r *http.Request) {
	q, ok := readDesktopRequest(r)
	if !ok {
		message(w, http.StatusBadRequest, "This desktop sign-in link isn't valid. Start again from the app.")
		return
	}
	user, err := a.webUser(r)
	if errors.Is(err, store.ErrNotFound) {
		http.Redirect(w, r, "/auth/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusFound)
		return
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	page(w, http.StatusOK, confirmPage, map[string]any{"User": user, "Request": q})
}

func (a *Auth) desktopApprove(w http.ResponseWriter, r *http.Request) {
	q, ok := readDesktopRequest(r)
	user, err := a.webUser(r)
	if !ok || err != nil {
		message(w, http.StatusBadRequest, "This desktop sign-in has expired. Start again from the app.")
		return
	}
	code := rand.Text()
	a.mu.Lock()
	for k, c := range a.codes {
		if time.Now().After(c.expires) {
			delete(a.codes, k)
		}
	}
	a.codes[code] = desktopCode{user.ID, q.Challenge, time.Now().Add(codeTTL)}
	a.mu.Unlock()
	target := url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", q.Port), Path: "/callback",
		RawQuery: url.Values{"code": {code}, "state": {q.State}}.Encode()}
	http.Redirect(w, r, target.String(), http.StatusSeeOther)
}

func (a *Auth) desktopToken(w http.ResponseWriter, r *http.Request) {
	var body struct{ Code, Verifier string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	a.mu.Lock()
	c, ok := a.codes[body.Code]
	delete(a.codes, body.Code) // one use, even if the verifier is wrong
	a.mu.Unlock()
	if !ok || time.Now().After(c.expires) || !same(Challenge(body.Verifier), c.challenge) {
		http.Error(w, "invalid or expired code", http.StatusForbidden)
		return
	}
	token, err := a.store.NewSession(r.Context(), c.userID, store.Desktop, desktopTTL)
	if err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]string{"token": token})
}

func (a *Auth) desktopLogout(w http.ResponseWriter, r *http.Request) {
	if token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		if err := a.store.EndSession(r.Context(), token); err != nil {
			a.fail(w, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// Challenge is the PKCE S256 challenge for a verifier.
func Challenge(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

func (a *Auth) setCookie(w http.ResponseWriter, name, value string, ttl time.Duration) {
	age := int(ttl.Seconds())
	if ttl < 0 {
		age = -1
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: age, HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteLaxMode})
}

func (a *Auth) fail(w http.ResponseWriter, err error) {
	slog.Error("sign-in failed", "err", err)
	message(w, http.StatusInternalServerError, "Something went wrong while signing in. Please try again.")
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// localPath stops next= from redirecting to another site.
func localPath(next string) string {
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\\\r\n\t") {
		return "/"
	}
	return next
}

const style = `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Heimwright</title>
<style>body{font:16px/1.5 system-ui,sans-serif;background:#f4f5f7;color:#111827;margin:0;padding:15vh 24px}main{max-width:420px;margin:auto;background:#fff;border:1px solid #d9dde3;border-radius:12px;padding:24px}h1{font-size:22px;margin:0 0 12px}button{font:inherit;font-weight:600;min-height:44px;padding:0 20px;border:0;border-radius:8px;background:#1d4ed8;color:#fff}a{color:#1d4ed8}</style><main>`

var (
	confirmPage = template.Must(template.New("confirm").Parse(style + `<h1>Connect the desktop app?</h1>
<p>The Heimwright desktop app on this computer will be signed in as <strong>{{.User.Name}}</strong>{{with .User.Email}} ({{.}}){{end}}. Only continue if you just asked it to sign in.</p>
<form method="post" action="/auth/desktop"><input type="hidden" name="port" value="{{.Request.Port}}"><input type="hidden" name="state" value="{{.Request.State}}"><input type="hidden" name="challenge" value="{{.Request.Challenge}}"><button>Connect</button></form></main>`))
	messagePage = template.Must(template.New("message").Parse(style + `<h1>Heimwright</h1><p>{{.}}</p><p><a href="/">Go to Heimwright</a></p></main>`))
)

func message(w http.ResponseWriter, status int, text string) { page(w, status, messagePage, text) }

func page(w http.ResponseWriter, status int, t *template.Template, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := t.Execute(w, data); err != nil {
		slog.Error("writing page", "err", err)
	}
}
