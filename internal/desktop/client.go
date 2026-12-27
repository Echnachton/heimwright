package desktop

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/Echnachton/heimwright/internal/api"
	"github.com/Echnachton/heimwright/internal/auth"
	"github.com/Echnachton/heimwright/internal/bundle"
	"github.com/Echnachton/heimwright/internal/store"
)

// ErrSignedOut means the server no longer accepts our token.
var ErrSignedOut = errors.New("please sign in again")

type client struct {
	server, token string
	http          *http.Client
}

func newClient(server, token string) *client {
	return &client{server, token, &http.Client{
		Timeout: time.Minute,
		// The API never redirects, so a redirect must not carry the token away.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// cleanServer accepts what people type, and insists on HTTPS except on this computer.
func cleanServer(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
		return "", errors.New("enter the server's address, such as https://heimwright.example.com")
	}
	ip := net.ParseIP(u.Hostname())
	local := u.Hostname() == "localhost" || (ip != nil && ip.IsLoopback())
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return "", errors.New("the server's address must start with https://")
	}
	return u.Scheme + "://" + u.Host, nil
}

func (c *client) do(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var r io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.server+path, r)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("couldn't reach the server: %w", err)
	}
	if res.StatusCode/100 == 2 {
		return res, nil
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized {
		return nil, ErrSignedOut
	}
	var e api.Error
	if json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&e) != nil || e.Error == "" {
		e.Error = "the server answered " + res.Status
	}
	return nil, errors.New(e.Error)
}

func (c *client) json(ctx context.Context, method, path string, body, out any) error {
	res, err := c.do(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(out)
}

func (c *client) session(ctx context.Context) (s api.Session, err error) {
	return s, c.json(ctx, "GET", "/api/session", nil, &s)
}

func (c *client) content(ctx context.Context, ws string) (v store.Content, err error) {
	return v, c.json(ctx, "GET", "/api/w/"+url.PathEscape(ws)+"/content", nil, &v)
}

func (c *client) bundle(ctx context.Context, ws, playbook string) (bundle.Bundle, error) {
	res, err := c.do(ctx, "GET", "/api/w/"+url.PathEscape(ws)+"/playbooks/"+url.PathEscape(playbook)+"/bundle", nil)
	if err != nil {
		return bundle.Bundle{}, err
	}
	defer res.Body.Close()
	return bundle.Read(res.Body)
}

func (c *client) addRun(ctx context.Context, ws string, r store.Run) error {
	return c.json(ctx, "POST", "/api/w/"+url.PathEscape(ws)+"/runs", r, nil)
}

// signIn sends the user to the browser and waits for them to approve there.
func (c *client) signIn(ctx context.Context, open func(url string) error) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	state, verifier := rand.Text(), oauth2.GenerateVerifier()
	codes := make(chan string, 1)
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/callback" || r.FormValue("state") != state {
			http.NotFound(w, r)
			return
		}
		select {
		case codes <- r.FormValue("code"):
		default:
		}
		io.WriteString(w, "Heimwright is connected. You can close this tab and go back to the app.\n")
	})}
	go srv.Serve(ln)
	defer srv.Shutdown(context.WithoutCancel(ctx)) // lets the browser get its answer

	q := url.Values{"port": {strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)}, "state": {state}, "challenge": {auth.Challenge(verifier)}}
	if err := open(c.server + "/auth/desktop?" + q.Encode()); err != nil {
		return "", fmt.Errorf("couldn't open your browser: %w", err)
	}
	select {
	case <-ctx.Done():
		return "", errors.New("sign-in wasn't completed")
	case code := <-codes:
		var out struct{ Token string }
		err := c.json(ctx, "POST", "/auth/desktop/token", map[string]string{"code": code, "verifier": verifier}, &out)
		return out.Token, err
	}
}
