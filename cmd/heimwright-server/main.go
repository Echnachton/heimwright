// Command heimwright-server serves the Heimwright web app and API.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Echnachton/heimwright/internal/api"
	"github.com/Echnachton/heimwright/internal/auth"
	"github.com/Echnachton/heimwright/internal/catalog"
	"github.com/Echnachton/heimwright/internal/store"
	"github.com/Echnachton/heimwright/web"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("stopped", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	var missing []string
	env := func(name, fallback string) string {
		if v := os.Getenv("HEIMWRIGHT_" + name); v != "" {
			return v
		}
		return fallback
	}
	need := func(name string) string {
		v := env(name, "")
		if v == "" {
			missing = append(missing, "HEIMWRIGHT_"+name)
		}
		return v
	}
	cfg := auth.Config{
		PublicURL:    strings.TrimRight(env("URL", "http://localhost:8080"), "/"),
		Issuer:       need("OIDC_ISSUER"),
		ClientID:     need("OIDC_CLIENT_ID"),
		ClientSecret: need("OIDC_CLIENT_SECRET"),
		Signups:      env("SIGNUPS", "closed"),
		Allowlist:    strings.FieldsFunc(env("ALLOWLIST", ""), func(r rune) bool { return r == ',' || r == ' ' }),
	}
	if len(missing) > 0 {
		return fmt.Errorf("set %s", strings.Join(missing, ", "))
	}

	cat, err := catalog.Load()
	if err != nil {
		return err
	}
	st, err := store.Open(env("DATA", "data"))
	if err != nil {
		return err
	}
	defer st.Close()
	au, err := auth.New(ctx, cfg, st)
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr: env("ADDR", "127.0.0.1:8080"), Handler: api.New(st, au, cat, web.FS()),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: time.Minute, WriteTimeout: 2 * time.Minute, IdleTimeout: 2 * time.Minute,
	}
	done := make(chan error, 1)
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		done <- srv.Shutdown(shutdown)
	}()
	slog.Info("listening", "addr", srv.Addr, "url", cfg.PublicURL)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return <-done
}
