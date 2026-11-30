package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"immich-social-view/internal/backend"
	"immich-social-view/internal/config"
	"immich-social-view/internal/immich"
	"immich-social-view/internal/logx"
	"immich-social-view/internal/server"
	"immich-social-view/internal/store"
	"immich-social-view/web"
)

func serveCmd() *cobra.Command {
	var path string
	c := &cobra.Command{
		Use:   "serve",
		Short: "Run the web server",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := loadConfig(cmd.Flags(), path)
			if err != nil {
				return fmt.Errorf("configuration: %w", err)
			}
			log := logx.New(os.Stderr, cfg.Level)
			if err := serve(cmd.Context(), cfg, log); err != nil {
				logx.Module(log, "main").Error(err.Error())
				cmd.SilenceErrors = true
				return err
			}
			return nil
		},
	}
	addConfigFlags(c.Flags(), &path)
	return c
}

func serve(ctx context.Context, cfg *config.Config, log *slog.Logger) error {
	mlog := logx.Module(log, "main")
	st, err := store.Open(cfg.Database)
	if err != nil {
		return err
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	keyHex, err := st.MetaGetOrInit(ctx, "session_key", server.NewSessionKey)
	if err != nil {
		return err
	}
	key, err := hex.DecodeString(keyHex)
	if err != nil {
		return fmt.Errorf("stored session key: %w", err)
	}

	sources := make(map[string]backend.Source)
	if dir := cfg.Backend.Local.Directory; dir != "" {
		local, err := backend.OpenLocal(dir)
		if err != nil {
			return fmt.Errorf("open local media directory: %w", err)
		}
		defer local.Close()
		sources[backend.LocalName] = local
	}
	if im := cfg.Backend.Immich; im.URL != "" {
		client := immich.New(im.URL, cfg.ImmichAPIKey, nil)
		source := backend.NewImmich(client, im.Tag, im.ScopeCacheTTL.Duration)
		sources[backend.ImmichName] = source
		// Avoid waiting on Immich at startup when the picker uses local media.
		if cfg.Backend.Default == backend.ImmichName {
			pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			t, err := source.Tag(pctx)
			cancel()
			if err != nil {
				logx.Module(log, "immich").Warn("cannot resolve tag at startup, will retry on demand", "tag", im.Tag, "err", err)
			} else {
				logx.Module(log, "immich").Info("using tag", "id", t.ID, "value", t.Value)
			}
		}
	}

	srv := &server.Server{
		Store:         st,
		Sources:       sources,
		DefaultSource: cfg.Backend.Default,
		Auth:          server.NewAuth(cfg.Password, cfg.PasswordHash, key, cfg.SessionTTL.Duration, cfg.CookieSecure),
		Static:        web.Dist(),
		Log:           log,
	}
	hs := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          slog.NewLogLogger(logx.Module(log, "http").Handler(), slog.LevelWarn),
	}
	errc := make(chan error, 1)
	go func() {
		mlog.Info("listening", "addr", cfg.Listen, "version", version, "config", cfg.File, "database", cfg.Database)
		errc <- hs.ListenAndServe()
	}()
	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		mlog.Info("shutting down")
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return hs.Shutdown(sctx)
	}
	return nil
}
