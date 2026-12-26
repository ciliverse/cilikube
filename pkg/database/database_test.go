package database

import (
	"bytes"
	"log"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestQueryLoggerHidesBoundValuesEvenOnError(t *testing.T) {
	var logs bytes.Buffer
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: queryLogger(log.New(&logs, "", 0))})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	defer conn.Close()

	require.Error(t, db.Exec("INSERT INTO missing (details) VALUES (?)", "secret-parameter").Error)
	require.Contains(t, logs.String(), "INSERT INTO missing")
	require.NotContains(t, logs.String(), "secret-parameter")
}
