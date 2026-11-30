// Command immich-social-view serves a timeline of posts built from Immich
// assets that carry a configured tag.
package main

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"immich-social-view/internal/config"
	"immich-social-view/internal/immich"
	"immich-social-view/internal/scope"
	"immich-social-view/internal/server"
	"immich-social-view/internal/store"
	"immich-social-view/web"
)

var version = "dev"

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "hash-password":
			hashPassword()
			return
		case "version", "--version", "-version":
			fmt.Println(version)
			return
		}
	}
	cfgPath := flag.String("config", "", "path to TOML config file (or $ISV_CONFIG)")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: %s [-config file.toml]\n       %s hash-password   (reads password from stdin)\n", os.Args[0], os.Args[0])
		flag.PrintDefaults()
	}
	flag.Parse()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(*cfgPath, log); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func hashPassword() {
	fmt.Fprint(os.Stderr, "password: ")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprintln(os.Stderr, "no password read")
		os.Exit(1)
	}
	pw := strings.TrimRight(line, "\r\n")
	if pw == "" {
		fmt.Fprintln(os.Stderr, "empty password")
		os.Exit(1)
	}
	h, err := server.HashPassword(pw)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(h)
}

func run(cfgPath string, log *slog.Logger) error {
	cfg, err := config.Load(cfgPath, nil)
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DatabasePath)
	if err != nil {
		return err
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	keyHex, err := st.MetaGetOrInit(ctx, "session_key", server.NewSessionKey)
	if err != nil {
		return err
	}
	key, err := hex.DecodeString(keyHex)
	if err != nil {
		return fmt.Errorf("stored session key: %w", err)
	}

	ic := immich.New(cfg.ImmichURL, cfg.ImmichAPIKey, nil)
	sc := scope.New(ic, cfg.Tag, cfg.ScopeCacheTTL.Duration)
	// Fail loudly on a bad key/tag, but keep running if Immich is just down.
	pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	if t, err := sc.Tag(pctx); err != nil {
		log.Warn("cannot resolve tag at startup; will retry on demand", "tag", cfg.Tag, "err", err)
	} else {
		log.Info("using tag", "id", t.ID, "value", t.Value)
	}
	cancel()

	srv := &server.Server{
		Store:  st,
		Immich: ic,
		Scope:  sc,
		Auth:   server.NewAuth(cfg.Password, cfg.PasswordHash, key, cfg.SessionTTL.Duration, cfg.CookieSecure),
		Static: web.Dist(),
		Log:    log,
	}
	hs := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errc := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.Listen, "version", version)
		errc <- hs.ListenAndServe()
	}()
	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		log.Info("shutting down")
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return hs.Shutdown(sctx)
	}
	return nil
}
