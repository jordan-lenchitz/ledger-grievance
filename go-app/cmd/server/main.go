package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/docs"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/config"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/domain"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/handler"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/middleware"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/repository"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/service"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/telemetry"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"golang.org/x/time/rate"
)

func main() {
	cfg := config.Load()

	var handlerOpts slog.HandlerOptions
	if cfg.LogLevel == "debug" {
		handlerOpts.Level = slog.LevelDebug
	} else {
		handlerOpts.Level = slog.LevelInfo
	}
	logger := slog.New(telemetry.NewContextHandler(slog.NewJSONHandler(os.Stdout, &handlerOpts)))
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)

	if err := run(ctx, cfg, logger); err != nil {
		logger.ErrorContext(ctx, "server exited with error", "error", err)
		stop()
		os.Exit(1)
	}
	stop()
}

func run(ctx context.Context, cfg *config.Config, logger *slog.Logger) error {
	shutdownOTEL, err := telemetry.SetupOTEL(ctx)
	if err != nil {
		return fmt.Errorf("setup otel: %w", err)
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := shutdownOTEL(shutdownCtx); err != nil {
			logger.ErrorContext(shutdownCtx, "failed to shutdown otel", "error", err)
		}
	}()

	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?parseTime=true", cfg.DBUser, cfg.DBPassword, cfg.DBHost, cfg.DBPort, cfg.DBName)
	db, err := connectDB(ctx, dsn, logger)
	if err != nil {
		return fmt.Errorf("connect database: %w", err)
	}
	defer func() { _ = db.Close() }()

	repo := repository.NewMySQLIncidentRepository(db)
	pkgsiteClient := service.NewPkgsiteClient()
	svc := service.NewIncidentService(repo, pkgsiteClient)
	h := handler.NewIncidentHandler(svc)

	router := newRouter(cfg, logger, db.PingContext, svc, h)

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.InfoContext(ctx, "starting server", "port", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		logger.InfoContext(ctx, "shutting down server...")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("server forced to shutdown: %w", err)
	}

	logger.InfoContext(shutdownCtx, "server exiting")
	return <-errCh
}

type incidentGetter interface {
	GetIncident(ctx context.Context, id uint64) (*domain.Incident, error)
}

func newRouter(cfg *config.Config, logger *slog.Logger, dbPing func(context.Context) error, svc incidentGetter, h *handler.IncidentHandler) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if dbPing != nil {
			if err := dbPing(r.Context()); err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]string{"status": "unhealthy", "error": "db unreachable"})
				return
			}
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "healthy"})
	})
	mux.Handle("GET /metrics", promhttp.Handler())
	mux.Handle("/swagger/", docs.Handler())

	if cfg.EnablePprof {
		mux.HandleFunc("GET /debug/pprof/", pprof.Index)
		mux.HandleFunc("GET /debug/pprof/cmdline", pprof.Cmdline)
		mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
		mux.HandleFunc("GET /debug/pprof/symbol", pprof.Symbol)
		mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)
		mux.Handle("GET /debug/pprof/allocs", pprof.Handler("allocs"))
		mux.Handle("GET /debug/pprof/block", pprof.Handler("block"))
		mux.Handle("GET /debug/pprof/goroutine", pprof.Handler("goroutine"))
		mux.Handle("GET /debug/pprof/heap", pprof.Handler("heap"))
		mux.Handle("GET /debug/pprof/mutex", pprof.Handler("mutex"))
		mux.Handle("GET /debug/pprof/threadcreate", pprof.Handler("threadcreate"))
	}

	if h != nil {
		h.RegisterRoutes(mux)
	}

	mws := []middleware.Middleware{
		middleware.Recovery(logger),
		middleware.RequestID(),
		middleware.SLAGuarantee(cfg.SLAGuaranteeMode),
		middleware.QuineNarrator(),
		func(next http.Handler) http.Handler {
			return otelhttp.NewHandler(next, "ledger-grievance")
		},
		middleware.Logger(logger),
	}
	if cfg.StrictCompliance {
		var lookup middleware.RecordedAtLookup
		if svc != nil {
			lookup = func(ctx context.Context, id uint64) (time.Time, error) {
				inc, err := svc.GetIncident(ctx, id)
				if err != nil {
					return time.Time{}, err
				}
				return inc.RecordedAt, nil
			}
		}
		mws = append(mws,
			middleware.StrictAccept(),
			middleware.ContentGatekeeper(),
			middleware.SubSecondPrecondition(lookup),
		)
	}
	mws = append(mws, middleware.CompassionateRateLimiter(rate.Limit(cfg.RateLimitRPS), cfg.RateLimitBurst))

	return middleware.Chain(mux, mws...)
}

func connectDB(ctx context.Context, dsn string, logger *slog.Logger) (*sql.DB, error) {
	return connectDBWithBackoff(ctx, dsn, logger, 10, 2*time.Second)
}

func connectDBWithBackoff(ctx context.Context, dsn string, logger *slog.Logger, attempts int, backoff time.Duration) (*sql.DB, error) {
	var err error
	for i := range attempts {
		var db *sql.DB
		db, err = sql.Open("mysql", dsn)
		if err == nil {
			err = db.PingContext(ctx)
			if err == nil {
				db.SetMaxOpenConns(25)
				db.SetMaxIdleConns(10)
				db.SetConnMaxLifetime(30 * time.Minute)
				db.SetConnMaxIdleTime(5 * time.Minute)
				return db, nil
			}
			_ = db.Close()
		}
		if logger != nil {
			logger.WarnContext(ctx, "failed to connect to database, retrying...", "attempt", i+1, "error", err)
		}
		if i+1 < attempts {
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return nil, err
}
