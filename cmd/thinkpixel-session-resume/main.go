//go:build linux

// thinkpixel-session-resume reconciles one operator-approved standalone resume.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/adapters/sessionresume"
	"github.com/bdobrica/ThinkPixelAR/internal/config"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func main() {
	if run() != nil {
		fmt.Fprintln(os.Stderr, "session resume unavailable; retain the same operation/config for reconciliation")
		os.Exit(1)
	}
}
func run() error {
	path := flag.String("config", os.Getenv("THINKPIXELAR_RESUME_CONFIG_FILE"), "protected operator resume configuration (or THINKPIXELAR_RESUME_CONFIG_FILE)")
	cleanup := flag.Bool("cleanup", false, "reconcile an already abandoned candidate; preserve checkpoint and PVCs")
	flag.Parse()
	if *path == "" {
		return errors.New("resume configuration path is required")
	}
	databaseURL := os.Getenv(config.EnvDatabaseURL)
	pingTimeout := 10 * time.Second
	if rawTimeout, ok := os.LookupEnv("THINKPIXELAR_STORAGE_TIMEOUT"); ok && rawTimeout != "" {
		parsed, err := time.ParseDuration(rawTimeout)
		if err != nil || parsed < time.Second || parsed > time.Minute {
			return errors.New("invalid storage timeout")
		}
		pingTimeout = parsed
	}
	if databaseURL == "" && os.Getenv(config.EnvConfigFile) != "" {
		cfg, err := config.Load(config.Options{})
		if err != nil {
			return err
		}
		databaseURL = cfg.Database.URL.Reveal()
		pingTimeout = cfg.Runtime.StorageTimeout.Duration()
	}
	if databaseURL == "" {
		return errors.New("database URL is required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := sql.Open("pgx", databaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(4)
	check, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	if err = db.PingContext(check); err != nil {
		return err
	}
	result, err := sessionresume.Run(ctx, db, *path, *cleanup)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
