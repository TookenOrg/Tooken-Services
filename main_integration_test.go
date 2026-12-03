//go:build integration

package main

import (
	"os"
	"testing"
)

func TestSetupDatabaseConnectsToConfiguredPostgres(t *testing.T) {
	testDBURL := os.Getenv("TEST_DATABASE_URL")
	if testDBURL == "" {
		t.Fatal("TEST_DATABASE_URL must be set when running integration tests")
	}

	t.Setenv("DATABASE_URL", testDBURL)
	db, err := setupDatabase()
	if err != nil {
		t.Fatalf("setupDatabase() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if err := db.Ping(); err != nil {
		t.Fatalf("db.Ping() error = %v", err)
	}
}
