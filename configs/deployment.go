package configs

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// Keep process secrets out of the YAML object saved by standalone settings.
func (d DatabaseConfig) postgresDSN() string {
	password := d.Password
	if override, ok := os.LookupEnv("CILIKUBE_POSTGRES_PASSWORD"); ok {
		password = override
	}
	mode := d.SSLMode
	if mode == "" {
		mode = "disable"
	} // retain the pre-HA standalone default
	quote := func(value string) string {
		return "'" + strings.NewReplacer("\\", "\\\\", "'", "\\'").Replace(value) + "'"
	}
	dsn := fmt.Sprintf("host=%s port=%d user=%s password=%s dbname=%s sslmode=%s connect_timeout=5", quote(d.Host), d.Port, quote(d.Username), quote(password), quote(d.Database), quote(mode))
	if d.SSLRootCert != "" {
		dsn += " sslrootcert=" + quote(d.SSLRootCert)
	}
	return dsn
}

func (c *Config) ValidateDeployment() error {
	if !c.HighAvailability {
		return nil
	}
	db := c.Database
	if !db.Enabled || c.GetStorageType() != "database" || (db.Type != "postgres" && db.Type != "postgresql") || IsDesktop() || os.Getenv("CILIKUBE_SHOWCASE") == "1" {
		return errors.New("high availability requires a shared PostgreSQL database and database storage")
	}
	if !strings.HasPrefix(db.Host, "/") {
		if db.SSLMode != "verify-full" {
			return errors.New("high availability requires PostgreSQL sslmode verify-full for TCP connections")
		}
		pass := db.Password
		if v, ok := os.LookupEnv("CILIKUBE_POSTGRES_PASSWORD"); ok {
			pass = v
		}
		if pass == "" || pass == "cilikube-password-change-in-production" || looksLikePlaceholderSecret(pass) {
			return errors.New("a PostgreSQL password is required")
		}
	}
	return nil
}
