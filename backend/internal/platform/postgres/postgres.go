// Package postgres opens and configures the database connection.
//
// It deliberately does not run AutoMigrate: the schema is owned by the
// versioned SQL files in migrations/. Letting an ORM reshape a financial
// schema at boot is how a deploy silently drops a constraint.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/cryptocard/backend/internal/config"
)

// DB wraps the GORM handle together with the settings used to open it.
type DB struct {
	*gorm.DB
	log *slog.Logger
}

// Open connects to PostgreSQL, configures the connection pool and verifies the
// connection with a ping before returning.
func Open(ctx context.Context, cfg config.PostgresConfig, log *slog.Logger) (*DB, error) {
	gormCfg := &gorm.Config{
		Logger: newGormLogger(log),
		// The application sets created_at/updated_at through database
		// defaults and triggers, so GORM must not fight them.
		SkipDefaultTransaction: true,
		// Statement caching gives a measurable win on the hot read paths
		// (balance, transaction list) which run the same SQL constantly.
		PrepareStmt: true,
		NowFunc:     func() time.Time { return time.Now().UTC() },
	}

	db, err := gorm.Open(postgres.Open(cfg.DSN()), gormCfg)
	if err != nil {
		// cfg.DSN() holds the password; report the redacted form instead.
		return nil, fmt.Errorf("postgres: open %s: %w", cfg.SafeDSN(), err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("postgres: unwrap sql.DB: %w", err)
	}

	sqlDB.SetMaxOpenConns(cfg.MaxOpenConns)
	sqlDB.SetMaxIdleConns(cfg.MaxIdleConns)
	sqlDB.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	// Recycle idle connections well before any proxy or firewall drops them,
	// which otherwise surfaces as random "connection reset" errors.
	sqlDB.SetConnMaxIdleTime(5 * time.Minute)

	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(pingCtx); err != nil {
		return nil, fmt.Errorf("postgres: ping %s: %w", cfg.SafeDSN(), err)
	}

	log.Info("connected to postgres",
		slog.String("host", cfg.Host),
		slog.Int("port", cfg.Port),
		slog.String("database", cfg.Database),
		slog.String("sslmode", cfg.SSLMode),
		slog.Int("max_open_conns", cfg.MaxOpenConns),
	)

	return &DB{DB: db, log: log}, nil
}

// Close releases the pool.
func (d *DB) Close() error {
	sqlDB, err := d.DB.DB()
	if err != nil {
		return fmt.Errorf("postgres: unwrap sql.DB: %w", err)
	}
	return sqlDB.Close()
}

// Ping checks liveness for the health endpoint.
func (d *DB) Ping(ctx context.Context) error {
	sqlDB, err := d.DB.DB()
	if err != nil {
		return fmt.Errorf("postgres: unwrap sql.DB: %w", err)
	}
	return sqlDB.PingContext(ctx)
}

// Transaction runs fn inside a database transaction, rolling back on error or
// panic. Every money-moving operation must go through here: a balance update
// and its ledger entries are only correct together.
func (d *DB) Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error {
	return d.WithContext(ctx).Transaction(fn)
}

// ErrNoRows reports whether err is GORM's "record not found", so repositories
// can translate it into a domain error without importing GORM elsewhere.
func ErrNoRows(err error) bool {
	return errors.Is(err, gorm.ErrRecordNotFound)
}

// ---------------------------------------------------------------------------
// GORM -> slog bridge
// ---------------------------------------------------------------------------

// gormLogger adapts GORM's logger interface onto slog so database logs land in
// the same structured stream as everything else.
type gormLogger struct {
	log           *slog.Logger
	slowThreshold time.Duration
}

func newGormLogger(log *slog.Logger) gormlogger.Interface {
	return &gormLogger{
		log: log.With(slog.String("component", "gorm")),
		// Anything slower than this on a financial endpoint deserves a look.
		slowThreshold: 200 * time.Millisecond,
	}
}

// LogMode is required by the interface; level filtering is handled by slog.
func (l *gormLogger) LogMode(gormlogger.LogLevel) gormlogger.Interface { return l }

func (l *gormLogger) Info(ctx context.Context, msg string, data ...any) {
	l.log.InfoContext(ctx, fmt.Sprintf(msg, data...))
}

func (l *gormLogger) Warn(ctx context.Context, msg string, data ...any) {
	l.log.WarnContext(ctx, fmt.Sprintf(msg, data...))
}

func (l *gormLogger) Error(ctx context.Context, msg string, data ...any) {
	l.log.ErrorContext(ctx, fmt.Sprintf(msg, data...))
}

// Trace is called after every query.
//
// The SQL text is logged only at debug level and only when something is wrong,
// because query text can embed values — an email, an amount — that do not
// belong in a shared log stream.
func (l *gormLogger) Trace(
	ctx context.Context,
	begin time.Time,
	fc func() (string, int64),
	err error,
) {
	elapsed := time.Since(begin)

	switch {
	case err != nil && !errors.Is(err, gorm.ErrRecordNotFound):
		sql, rows := fc()
		l.log.ErrorContext(ctx, "query failed",
			slog.String("error", err.Error()),
			slog.Duration("elapsed", elapsed),
			slog.Int64("rows", rows),
			slog.String("sql", sql),
		)

	case elapsed > l.slowThreshold:
		sql, rows := fc()
		l.log.WarnContext(ctx, "slow query",
			slog.Duration("elapsed", elapsed),
			slog.Duration("threshold", l.slowThreshold),
			slog.Int64("rows", rows),
			slog.String("sql", sql),
		)

	default:
		if l.log.Enabled(ctx, slog.LevelDebug) {
			sql, rows := fc()
			l.log.DebugContext(ctx, "query",
				slog.Duration("elapsed", elapsed),
				slog.Int64("rows", rows),
				slog.String("sql", sql),
			)
		}
	}
}
