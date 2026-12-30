package main

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"os"
	"os/signal"
	"syscall"

	httpadapter "github.com/bdobrica/ThinkPixelAR/internal/adapters/http"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/postgres"
	agentdhost "github.com/bdobrica/ThinkPixelAR/internal/adapters/sandboxtransport/host"
	sessions "github.com/bdobrica/ThinkPixelAR/internal/app/session"
	"github.com/bdobrica/ThinkPixelAR/internal/config"
	"github.com/bdobrica/ThinkPixelAR/internal/ports/clock"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
	"github.com/bdobrica/ThinkPixelAR/internal/telemetry"
	_ "github.com/jackc/pgx/v5/stdlib"
	"go.opentelemetry.io/otel"
)

var version = "development"

func main() {
	logger := telemetry.NewJSONLogger(os.Stderr, telemetry.LogOptions{})
	if err := run(); err != nil {
		logger.Error("service stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(config.Options{})
	if err != nil {
		return err
	}
	level, err := cfg.Logging.SlogLevel()
	if err != nil {
		return err
	}
	logger := telemetry.NewJSONLogger(os.Stderr, telemetry.LogOptions{Level: level, Secrets: cfg.Secrets()})
	authenticate, err := httpadapter.NewLocalAuthentication(cfg, clock.UTC{})
	if err != nil {
		return err
	}
	if cfg.Authentication.Mode == config.AuthenticationLocal {
		logger.Warn("local API authentication enabled for development/test only", "authentication_mode", config.AuthenticationLocal)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(error) { logger.Warn("OpenTelemetry reported an error") }))
	tracing, err := telemetry.NewProcessTracing(ctx, telemetry.TraceOptions{
		ServiceName: "thinkpixelar", ServiceVersion: version, Environment: string(cfg.Environment), SetGlobal: true,
	})
	if err != nil {
		return err
	}
	defer func() {
		shutdown, cancel := context.WithTimeout(context.Background(), cfg.HTTP.ShutdownTimeout.Duration())
		defer cancel()
		if err := tracing.Shutdown(shutdown); err != nil {
			logger.Warn("trace shutdown incomplete")
		}
	}()
	options := httpadapter.Options{
		Config: cfg.HTTP, Clock: clock.UTC{}, Logger: logger, Tracer: tracing.Tracer("thinkpixelar/http"),
		Metrics: telemetry.NewMetrics(), AuthenticateSession: authenticate,
	}
	runtimePath, agentdPath := cfg.Runtime.WorkspaceConfigFile, cfg.Runtime.AgentdConfigFile
	var worker *runtimeWorker
	if (runtimePath == "") != (agentdPath == "") || runtimePath != "" && cfg.LocalSessions == nil {
		return errRuntimeConfig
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
		db.SetMaxOpenConns(cfg.Database.MaxOpenConns)
		db.SetMaxIdleConns(cfg.Database.MaxIdleConns)
		options.Ready = func(ctx context.Context) error {
			check, cancel := context.WithTimeout(ctx, cfg.Runtime.StorageTimeout.Duration())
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
		if runtimePath != "" {
			worker, err = openRuntime(ctx, runtimePath, cfg, store, db, catalog, &options)
			if err != nil {
				return err
			}
		}
	}
	var agentd *agentdhost.Host
	if agentdPath != "" {
		kc, err := cfg.KubernetesConfig()
		if err != nil {
			return agentdhost.ErrHost
		}
		var governed []postgres.LiveRun
		if worker != nil && worker.governed != nil {
			governed = []postgres.LiveRun{worker.governed.live}
		}
		agentd, err = agentdhost.Open(ctx, agentdPath, cfg.Database, kc, cfg.Runtime, logger, governed...)
		if err != nil {
			return err
		}
		defer agentd.Close()
	}
	if worker != nil {
		options.SessionLifecycle = &runtimeLifecycle{worker: worker, agentd: agentd}
	}
	server, err := httpadapter.NewServer(options)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", cfg.HTTP.ListenAddress)
	if err != nil {
		return err
	}
	logger.Info("http server started", "address", listener.Addr().String(), "version", version)
	done := make(chan error, 4)
	count := 1
	go func() { done <- server.Serve(ctx, listener) }()
	if worker != nil {
		count++
		go func() { done <- worker.run(ctx) }()
	}
	if agentd != nil {
		count++
		count++
		logger.Info("authenticated agentd listener started")
		go func() { done <- worker.runExecutions(ctx, agentd) }()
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
