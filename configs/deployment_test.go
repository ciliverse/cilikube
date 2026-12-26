package configs

import (
	"strings"
	"testing"
)

func TestDeploymentRequiresSharedSecureDatabase(t *testing.T) {
	t.Setenv("CILIKUBE_DESKTOP", "")
	t.Setenv("CILIKUBE_SHOWCASE", "")
	t.Setenv("CILIKUBE_POSTGRES_PASSWORD", "random 'password\\=x")
	c := Config{HighAvailability: true, Storage: StorageConfig{Type: "database"}, Database: DatabaseConfig{Enabled: true, Type: "postgresql", Host: "db.example.org", Port: 5432, Database: "ck", Username: "ck", SSLMode: "verify-full", SSLRootCert: "/certs/pg root.crt"}}
	if err := c.ValidateDeployment(); err != nil {
		t.Fatal(err)
	}
	if dsn := c.GetDSN(); !strings.Contains(dsn, `password='random \'password\\=x'`) || !strings.Contains(dsn, `sslrootcert='/certs/pg root.crt'`) || c.Database.Password != "" {
		t.Fatal("DSN must quote values without mutating config")
	}
	for _, change := range []func(*Config){
		func(c *Config) { c.Database.Type = "sqlite" },
		func(c *Config) { c.Storage.Type = "memory" },
		func(c *Config) { c.Database.Enabled = false },
		func(c *Config) { c.Database.SSLMode = "require" },
	} {
		invalid := c
		change(&invalid)
		if invalid.ValidateDeployment() == nil {
			t.Fatal("accepted deployment without shared, verified database")
		}
	}
	t.Setenv("CILIKUBE_POSTGRES_PASSWORD", "")
	if c.ValidateDeployment() == nil {
		t.Fatal("empty PostgreSQL password accepted")
	}
	c.Database.Host = "/var/run/postgresql"
	if err := c.ValidateDeployment(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CILIKUBE_DESKTOP", "true")
	if c.ValidateDeployment() == nil {
		t.Fatal("desktop cannot share state across servers")
	}
	c.HighAvailability = false
	if err := c.ValidateDeployment(); err != nil {
		t.Fatal(err)
	}
}
