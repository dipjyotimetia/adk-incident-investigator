// Package sessionstore opens the ADK session service on SQLite or Postgres.
// Paused approvals are rebuilt from this event history, so they survive a restart.
package sessionstore

import (
	"fmt"
	"strings"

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
func Open(dsn string) (session.Service, error) {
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
	if err := database.AutoMigrate(svc); err != nil {
		return nil, fmt.Errorf("session migrate: %w", err)
	}
	return svc, nil
}
