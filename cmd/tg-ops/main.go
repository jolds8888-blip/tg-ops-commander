package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/jolds8888-blip/tg-ops-commander/internal/bot"
	"github.com/jolds8888-blip/tg-ops-commander/internal/config"
	"github.com/jolds8888-blip/tg-ops-commander/internal/docker"
	"github.com/jolds8888-blip/tg-ops-commander/internal/sysinfo"
)

func main() {
	envFile := flag.String("env", ".env", "Path to optional .env config file")
	statusJSON := flag.Bool("status-json", false, "Print single host telemetry JSON snapshot and exit")
	flag.Parse()

	cfg, err := config.Load(*envFile)
	if err != nil {
		log.Fatalf("config load failed: %v", err)
	}

	if *statusJSON {
		snap, err := sysinfo.Collect(cfg.WatchDiskPath)
		if err != nil {
			log.Fatalf("telemetry failed: %v", err)
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(snap); err != nil {
			log.Fatalf("json encode failed: %v", err)
		}
		return
	}

	if err := cfg.ValidateBot(); err != nil {
		log.Fatalf("security validation failed: %v", err)
	}

	logger := log.New(os.Stdout, "[tg-ops] ", log.LstdFlags|log.LUTC)
	logger.Printf("starting tg-ops-commander token=%s admins=%v allow_restart=%d watch_disk=%s",
		config.RedactToken(cfg.BotToken),
		cfg.OrderedAllowedIDs(),
		len(cfg.AllowedContainers),
		cfg.WatchDiskPath,
	)

	client := bot.NewClient(cfg.APIBaseURL, cfg.BotToken)
	inspector := docker.NewInspector(nil, cfg.AllowedContainers)
	commander := bot.NewCommander(cfg, client, inspector, logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Notify the first admin only if STARTUP_PING=true to stay quiet on test restarts.
	if os.Getenv("STARTUP_PING") == "true" {
		ids := cfg.OrderedAllowedIDs()
		if len(ids) > 0 {
			host, _ := os.Hostname()
			_ = client.SendMessage(ctx, ids[0], fmt.Sprintf("<b>tg-ops-commander</b> online on <code>%s</code>", host), nil)
		}
	}

	if err := commander.Run(ctx); err != nil {
		logger.Fatalf("runtime error: %v", err)
	}
	logger.Println("graceful shutdown complete")
}
