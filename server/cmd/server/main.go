package main

import (
	"flag"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"veredacam/server/internal/api"
	"veredacam/server/internal/auth"
	"veredacam/server/internal/config"
	"veredacam/server/internal/notify"
	"veredacam/server/internal/store"
	"veredacam/server/internal/ws"
)

func main() {
	resetPass := flag.String("reset-password", "", "Reset owner password and exit")
	viewerDir := flag.String("viewer-dir", "../viewer", "Directory containing web viewer assets")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg := config.Load()

	dbPath := filepath.Join(cfg.DataDir, "veredacam.db")
	st, err := store.Open(dbPath)
	if err != nil {
		logger.Error("failed opening sqlite", "path", dbPath, "err", err)
		os.Exit(1)
	}
	defer st.Close()

	if *resetPass != "" {
		h, err := auth.HashPassword(*resetPass)
		if err != nil {
			logger.Error("invalid password", "err", err)
			os.Exit(1)
		}
		if err := st.SetOwnerPassword(h); err != nil {
			logger.Error("failed updating password", "err", err)
			os.Exit(1)
		}
		logger.Info("owner password updated successfully")
		return
	}

	initHash, err := auth.HashPassword(cfg.OwnerPassword)
	if err != nil {
		logger.Error("invalid initial owner password", "err", err)
		os.Exit(1)
	}
	if err := st.EnsureOwner(initHash); err != nil {
		logger.Error("failed ensuring owner account", "err", err)
		os.Exit(1)
	}

	_ = os.MkdirAll(cfg.RecordingsDir, 0o755)

	hub := ws.NewHub(st, logger)
	tg := notify.NewTelegram(cfg.TelegramBotToken, cfg.TelegramChatID, logger)
	staticFS := os.DirFS(*viewerDir)
	srv, err := api.New(cfg, st, hub, tg, staticFS, logger)
	if err != nil {
		logger.Error("failed creating api server", "err", err)
		os.Exit(1)
	}

	// Daily retention cleanup goroutine
	go func() {
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for range ticker.C {
			cutoff := time.Now().UTC().AddDate(0, 0, -cfg.RetentionDays)
			old, err := st.DeleteOldEvents(cutoff)
			if err == nil {
				for _, ev := range old {
					api.RemoveEventFiles(ev)
				}
				if len(old) > 0 {
					logger.Info("retention cleanup removed old events", "count", len(old))
				}
			}
		}
	}()

	logger.Info(
		"veredacam server starting",
		"addr", cfg.ListenAddr,
		"db", dbPath,
		"recordingsDir", cfg.RecordingsDir,
		"telegramEnabled", tg.Enabled(),
		"rtspHost", cfg.MediaMTXRTSPHost,
		"whepUpstream", cfg.MediaMTXWHEPURL,
		"allowedOrigins", cfg.AllowedOrigins,
	)

	if err := http.ListenAndServe(cfg.ListenAddr, srv.Handler()); err != nil {
		logger.Error("http server stopped", "err", err)
		os.Exit(1)
	}
}
