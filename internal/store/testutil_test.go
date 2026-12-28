package store

import (
	"context"
	"os"
	"strings"
	"testing"
)

func testDBConfig(t *testing.T) Config {
	t.Helper()
	if raw := strings.TrimSpace(os.Getenv("PLANNER_TEST_DB")); raw != "" {
		cfg, err := ParseDBURL(raw)
		if err != nil {
			t.Fatalf("resolve test database: %v", err)
		}
		return cfg
	}
	if dsn := strings.TrimSpace(os.Getenv("PLANNER_TEST_DSN")); dsn != "" {
		return ConfigFromDSN(dsn)
	}
	t.Skip("PLANNER_TEST_DB and PLANNER_TEST_DSN not set")
	return Config{}
}

func openTestStore(t *testing.T) *Store {
	t.Helper()
	cfg := testDBConfig(t)
	store, err := Open(context.Background(), cfg)
	if err != nil {
		t.Fatalf("openStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}
