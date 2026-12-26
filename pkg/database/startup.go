package database

import (
	"context"
	"database/sql/driver"
	"time"

	"gorm.io/gorm"
)

// Hold a dedicated session across all GORM and Casbin migrations. PostgreSQL
// releases the advisory lock if a process exits partway through bootstrap.
func StartupLock(db *gorm.DB) (func(), error) {
	if db.Dialector.Name() != "postgres" {
		return func() {}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	pool, err := db.DB()
	if err != nil {
		return nil, err
	}
	conn, err := pool.Conn(ctx)
	if err != nil {
		return nil, err
	}
	release := func() {
		defer conn.Close()
		end, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := conn.ExecContext(end, "SELECT pg_advisory_unlock(112900101, 1)"); err != nil {
			// Don't give a connection with unknown session state back to the pool.
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		}
	}
	if _, err = conn.ExecContext(ctx, "SELECT pg_advisory_lock(112900101, 1)"); err != nil {
		release()
		return nil, err
	}
	return release, nil
}
