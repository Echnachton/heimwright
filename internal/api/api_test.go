package api

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coreos/go-oidc/v3/oidc/oidctest"

	"github.com/Echnachton/heimwright/internal/auth"
	"github.com/Echnachton/heimwright/internal/bundle"
	"github.com/Echnachton/heimwright/internal/catalog"
	"github.com/Echnachton/heimwright/internal/playbook"
	"github.com/Echnachton/heimwright/internal/store"
)

// provider is a fake OIDC provider that signs in whoever `subject` names.
type provider struct {
	*httptest.Server
	subject string
	nonce   string
}

func newProvider(t *testing.T) *provider {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &provider{subject: "ada"}
	mux := http.NewServeMux()
	p.Server = httptest.NewServer(mux)
	t.Cleanup(p.Close)
	keys := &oidctest.Server{PublicKeys: []oidctest.PublicKey{{PublicKey: key.Public(), KeyID: "k", Algorithm: "RS256"}}}
	keys.SetIssuer(p.URL)
	mux.Handle("/", keys)
	mux.HandleFunc("/auth", func(w http.ResponseWriter, r *http.Request) {
		p.nonce = r.FormValue("nonce")
		http.Redirect(w, r, r.FormValue("redirect_uri")+"?code=c&state="+url.QueryEscape(r.FormValue("state")), http.StatusFound)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		claims, _ := json.Marshal(map[string]any{
			"iss": p.URL, "aud": "client", "sub": p.subject, "exp": time.Now().Add(time.Hour).Unix(),
			"nonce": p.nonce, "name": p.subject, "email": p.subject + "@example.com", "email_verified": true,
		})
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": "a", "token_type": "Bearer", "id_token": oidctest.SignIDToken(key, "k", "RS256", string(claims))})
	})
	return p
}

type env struct {
	t        *testing.T
	url      string
	provider *provider
}

func setup(t *testing.T, signups string) env {
	t.Helper()
	p := newProvider(t)
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	var h http.Handler
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r) }))
	t.Cleanup(srv.Close)
	au, err := auth.New(t.Context(), auth.Config{PublicURL: srv.URL, Issuer: p.URL, ClientID: "client", ClientSecret: "s",
		Signups: signups, Allowlist: []string{"ADA@example.com"}}, st)
	if err != nil {
		t.Fatal(err)
	}
	h = New(st, au, cat, fstest.MapFS{"index.html": {Data: []byte("app")}})
	return env{t, srv.URL, p}
}

type client struct {
	env
	http  *http.Client
	token string
	ws    string
}

func (e env) signIn(subject string) *client {
	e.t.Helper()
	e.provider.subject = subject
	jar, _ := cookiejar.New(nil)
	c := &client{env: e, http: &http.Client{Jar: jar}}
	res, err := c.http.Get(e.url + "/auth/login?next=/x")
	if err != nil {
		e.t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 || res.Request.URL.Path != "/x" {
		e.t.Fatalf("sign-in ended at %s with %d", res.Request.URL, res.StatusCode)
	}
	var s Session
	c.call("GET", "/api/session", nil, nil, 200, &s)
	if len(s.Workspaces) != 1 {
		e.t.Fatalf("session = %+v", s)
	}
	c.ws = "/api/w/" + s.Workspaces[0].ID
	return c
}

func (c *client) call(method, path string, body any, headers map[string]string, want int, out any) {
	c.t.Helper()
	data, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, c.url+path, bytes.NewReader(data))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	got, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		c.t.Fatalf("%s %s = %d, want %d: %s", method, path, res.StatusCode, want, got)
	}
	switch out := out.(type) {
	case nil:
	case *[]byte:
		*out = got
	default:
		if err := json.Unmarshal(got, out); err != nil {
			c.t.Fatal(err)
		}
	}
}

func TestConfigureAndBundle(t *testing.T) {
	c := setup(t, "open").signIn("ada")
	var content store.Content
	c.call("GET", c.ws+"/content", nil, nil, 200, &content)
	c.call("GET", c.ws+"/playbooks/web-server/bundle", nil, nil, 422, nil) // no targets yet

	inv := playbook.Inventory{Groups: []playbook.Group{{Name: "web", Hosts: []playbook.Host{{Name: "web-01"}}}}}
	c.call("PUT", c.ws+"/inventory", inv, nil, 428, nil)
	c.call("PUT", c.ws+"/inventory", inv, map[string]string{"If-Match": content.ETags["inventory"]}, 200, nil)
	c.call("PUT", c.ws+"/inventory", inv, map[string]string{"If-Match": "stale"}, 412, nil)

	var p playbook.Playbook
	for _, x := range content.Playbooks {
		if x.ID == "web-server" {
			p = x
		}
	}
	p.Targets, p.Values = []string{"web"}, map[string]string{"domain": "ada.test"}
	c.call("PUT", c.ws+"/playbooks/web-server", p, map[string]string{"If-Match": content.ETags["playbooks/web-server"]}, 200, nil)

	var packed []byte
	c.call("GET", c.ws+"/playbooks/web-server/bundle", nil, nil, 200, &packed)
	b, err := bundle.Read(bytes.NewReader(packed))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b.Files["playbook.yml"]), "domain: ada.test") || b.Files["templates/site.conf.j2"] == nil {
		t.Errorf("bundle = %q", b.Files)
	}
	c.call("DELETE", c.ws+"/blocks/nginx", nil, map[string]string{"If-Match": content.ETags["blocks/nginx"]}, 409, nil)
}

func TestOutsidersSeeNothing(t *testing.T) {
	e := setup(t, "open")
	ada, eve := e.signIn("ada"), e.signIn("eve")
	anon := &client{env: e, http: &http.Client{}}
	for _, r := range [][2]string{
		{"GET", "/content"}, {"PUT", "/blocks/x"}, {"PUT", "/playbooks/x"}, {"PUT", "/files/x"}, {"PUT", "/inventory"}, {"DELETE", "/blocks/x"},
		{"POST", "/compile/block"}, {"POST", "/compile/playbook"}, {"GET", "/playbooks/web-server/bundle"}, {"GET", "/runs"}, {"POST", "/runs"},
	} {
		eve.call(r[0], ada.ws+r[1], map[string]string{}, nil, 404, nil)
		anon.call(r[0], ada.ws+r[1], map[string]string{}, nil, 401, nil)
	}
}

func TestCrossSiteWritesAreRefused(t *testing.T) {
	c := setup(t, "open").signIn("ada")
	c.call("POST", "/auth/logout", nil, map[string]string{"Sec-Fetch-Site": "cross-site"}, 403, nil)
	c.call("GET", "/api/session", nil, nil, 200, nil)
	c.call("POST", "/auth/logout", nil, nil, 204, nil)
	c.call("GET", "/api/session", nil, nil, 401, nil)
}

func TestSignups(t *testing.T) {
	for signups, allowed := range map[string]map[string]bool{"closed": {"ada": false}, "allowlist": {"ada": true, "eve": false}} {
		e := setup(t, signups)
		for who, ok := range allowed {
			e.provider.subject = who
			jar, _ := cookiejar.New(nil)
			res, err := (&http.Client{Jar: jar}).Get(e.url + "/auth/login")
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if (res.StatusCode == 200) != ok {
				t.Errorf("%s, %s: status %d", signups, who, res.StatusCode)
			}
		}
	}
}

func TestLoginOnlyReturnsToThisSite(t *testing.T) {
	e := setup(t, "open")
	for _, next := range []string{"https://evil.test", "//evil.test", `/\evil.test`, "/\t/evil.test"} {
		jar, _ := cookiejar.New(nil)
		res, err := (&http.Client{Jar: jar}).Get(e.url + "/auth/login?next=" + url.QueryEscape(next))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if got := res.Request.URL.String(); got != e.url+"/" {
			t.Errorf("next=%q went to %s", next, got)
		}
	}
}

func TestDesktopSignIn(t *testing.T) {
	c := setup(t, "open").signIn("ada")
	verifier := strings.Repeat("v", 43)
	c.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	approve := func() string {
		res, err := c.http.PostForm(c.url+"/auth/desktop", url.Values{"port": {"45678"}, "state": {strings.Repeat("s", 16)}, "challenge": {auth.Challenge(verifier)}})
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		loc, err := res.Location()
		if err != nil || loc.Host != "127.0.0.1:45678" {
			t.Fatalf("redirect = %v, %v", loc, err)
		}
		return loc.Query().Get("code")
	}

	code := approve()
	c.call("POST", "/auth/desktop/token", map[string]string{"code": code, "verifier": "wrong"}, nil, 403, nil)
	c.call("POST", "/auth/desktop/token", map[string]string{"code": code, "verifier": verifier}, nil, 403, nil) // burnt

	var out struct{ Token string }
	c.call("POST", "/auth/desktop/token", map[string]string{"code": approve(), "verifier": verifier}, nil, 200, &out)
	d := &client{env: c.env, http: &http.Client{}, token: out.Token, ws: c.ws}
	d.call("GET", "/api/session", nil, nil, 200, nil)

	now := time.Now()
	run := store.Run{ID: strings.Repeat("r", 16), PlaybookID: "web-server", PlaybookName: "Web", Hash: strings.Repeat("a", 64), Mode: "run",
		StartedAt: now, FinishedAt: now, Hosts: []store.HostResult{{Name: "web-01", Status: "ok"}}}
	d.call("POST", c.ws+"/runs", run, nil, 204, nil)
	d.call("POST", c.ws+"/runs", run, nil, 204, nil) // a retried upload
	var runs []store.Run
	d.call("GET", c.ws+"/runs", nil, nil, 200, &runs)
	if len(runs) != 1 || runs[0].User != "ada" {
		t.Errorf("runs = %+v", runs)
	}

	d.call("POST", "/auth/desktop/logout", nil, nil, 204, nil)
	d.call("GET", "/api/session", nil, nil, 401, nil)
}
