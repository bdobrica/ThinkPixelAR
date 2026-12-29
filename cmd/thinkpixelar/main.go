package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	httpadapter "github.com/bdobrica/ThinkPixelAR/internal/adapters/http"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/postgres"
	agentdhost "github.com/bdobrica/ThinkPixelAR/internal/adapters/sandboxtransport/host"
	sessions "github.com/bdobrica/ThinkPixelAR/internal/app/session"
	"github.com/bdobrica/ThinkPixelAR/internal/config"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/clock"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
	"github.com/bdobrica/ThinkPixelAR/internal/telemetry"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func main() {
	logger := telemetry.NewJSONLogger(os.Stderr, telemetry.LogOptions{})
	if err := run(logger); err != nil {
		logger.Error("service stopped", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load(config.Options{})
	if err != nil {
		return err
	}
	authenticate, err := httpadapter.NewLocalAuthentication(cfg, clock.UTC{})
	if err != nil {
		return err
	}
	if cfg.Authentication.Mode == config.AuthenticationLocal {
		logger.Warn("local API authentication enabled for development/test only", "authentication_mode", config.AuthenticationLocal)
	}
	tracing, err := telemetry.NewTracing(telemetry.TraceOptions{ServiceName: "thinkpixelar", Environment: string(cfg.Environment), SetGlobal: true})
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	defer func() { _ = tracing.Shutdown(context.Background()) }()
	options := httpadapter.Options{
		Config: cfg.HTTP, Clock: clock.UTC{}, Logger: logger, Tracer: tracing.Tracer("thinkpixelar/http"),
		Metrics: telemetry.NewMetrics(), AuthenticateSession: authenticate,
	}
	demoPath, demoEnabled := os.LookupEnv(demoConfigEnv)
	var demo *demoWorker
	if demoEnabled && cfg.LocalSessions == nil {
		return errDemoConfig
	}
	if cfg.LocalSessions != nil {
		catalog, err := cfg.LocalSessions.Catalog()
		if err != nil {
			return err
		}
		db, err := sql.Open("pgx", cfg.Database.URL.Reveal())
		if err != nil {
			return errors.New("could not configure local Session database")
		}
		defer db.Close()
		options.Ready = func(ctx context.Context) error {
			check, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			return db.PingContext(check)
		}
		if err := options.Ready(ctx); err != nil {
			return errors.New("could not connect to local Session database")
		}
		store, err := postgres.NewStore(db)
		if err != nil {
			return err
		}
		// Only the configured local principal can use this route. Its replay
		// scope is enforced by the creator; tenant status is checked in the DB.
		tenantID := primitives.ID(cfg.Authentication.TenantID)
		access := func(_ context.Context, caller sessions.Caller, _ sessions.CreateRequest, _ primitives.ID) error {
			if caller.TenantID != tenantID {
				return sessions.ErrForbidden
			}
			return nil
		}
		options.Sessions, err = sessions.NewCreator(store.ActiveTenantOnly(), catalog, options.Clock, access)
		if err != nil {
			return err
		}
		if demoEnabled {
			demo, err = openDemo(ctx, demoPath, cfg, store, db, catalog, &options)
			if err != nil {
				return err
			}
		}
	}
	var agentd *agentdhost.Host
	if path, enabled := os.LookupEnv(agentdhost.ConfigEnvironment); enabled {
		kc, err := config.LoadKubernetes(os.LookupEnv)
		if err != nil {
			return agentdhost.ErrHost
		}
		var governed []postgres.LiveRun
		if demo != nil && demo.governed != nil {
			governed = []postgres.LiveRun{demo.governed.live}
		}
		agentd, err = agentdhost.Open(ctx, path, cfg.Database.URL, kc, logger, governed...)
		if err != nil {
			return err
		}
		defer agentd.Close()
	}
	if agentd.DemoEnabled() && demo == nil {
		return errDemoConfig
	}
	if demo != nil && demo.governed != nil && !agentd.DemoEnabled() {
		return errDemoConfig
	}
	server, err := httpadapter.NewServer(options)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", cfg.HTTP.ListenAddress)
	if err != nil {
		return err
	}
	logger.Info("http server started", "address", listener.Addr().String())
	done := make(chan error, 4)
	count := 1
	go func() { done <- server.Serve(ctx, listener) }()
	if demo != nil {
		count++
		go func() { done <- demo.run(ctx) }()
	}
	if agentd.DemoEnabled() {
		count++
		go func() { done <- demo.runExecutions(ctx, agentd) }()
	}
	if agentd != nil {
		count++
		logger.Info("authenticated agentd listener started")
		go func() { done <- agentd.Run(ctx) }()
	}
	var result error
	for range count {
		err := <-done
		stop()
		if err != nil && !errors.Is(err, context.Canceled) && result == nil {
			result = err
		}
	}
	return result
}
