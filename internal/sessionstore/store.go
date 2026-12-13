// Package sessionstore opens the ADK session service on SQLite or Postgres.
// Paused approvals are rebuilt from this event history, so they survive a restart.
package sessionstore

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/session/database"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Open returns a persistent session.Service. A DSN starting with postgres
// uses Postgres. Anything else is a SQLite DSN (a file path or a file: URI).
// Callers must keep the process that holds the service alive; the tables are
// created with database.AutoMigrate on every open.
func Open(ctx context.Context, dsn string) (session.Service, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, fmt.Errorf("session DSN is empty")
	}
	var dial gorm.Dialector
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		dial = postgres.Open(dsn)
	} else {
		dial = sqlite.Open(dsn)
	}
	svc, err := database.NewSessionService(dial, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return nil, fmt.Errorf("session database: %w", err)
	}
	// Fraud and dispute migrate the same tables at startup. Postgres can
	// reject the loser with a duplicate pg_type. The type is committed by
	// the winner, so a short retry succeeds.
	var migrateErr error
	for attempt := range 8 {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("session migrate: %w", err)
		}
		migrateErr = database.AutoMigrate(svc)
		if migrateErr == nil || !strings.Contains(migrateErr.Error(), "SQLSTATE 23505") {
			break
		}
		timer := time.NewTimer(time.Duration(40*(attempt+1)) * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, fmt.Errorf("session migrate: %w", ctx.Err())
		case <-timer.C:
		}
	}
	if migrateErr != nil {
		return nil, fmt.Errorf("session migrate: %w", migrateErr)
	}
	return svc, nil
}
