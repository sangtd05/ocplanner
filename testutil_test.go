package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"
)

func testDBConfig(t *testing.T) dbConfig {
	t.Helper()
	if raw := strings.TrimSpace(os.Getenv("PLANNER_TEST_DB")); raw != "" {
		cfg, err := parseDBURL(raw)
		if err != nil {
			t.Fatalf("resolve test database: %v", err)
		}
		return cfg
	}
	if dsn := strings.TrimSpace(os.Getenv("PLANNER_TEST_DSN")); dsn != "" {
		return configFromDSN(dsn)
	}
	t.Skip("PLANNER_TEST_DB and PLANNER_TEST_DSN not set")
	return dbConfig{}
}

func openTestStore(t *testing.T) *Store {
	t.Helper()
	cfg := testDBConfig(t)
	store, err := openStore(context.Background(), cfg.Driver, cfg.DSN)
	if err != nil {
		t.Fatalf("openStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func newStringReader(s string) io.Reader { return strings.NewReader(s) }

var hrefRE = regexp.MustCompile(`<href[^>]*>([^<]+)</href>`)

func extractHrefs(xml string) []string {
	all := hrefRE.FindAllStringSubmatch(xml, -1)
	out := make([]string, 0, len(all))
	for _, m := range all {
		out = append(out, m[1])
	}
	return out
}

func parseBulkCounts(body []byte) (bulkResponse, error) {
	var r bulkResponse
	err := json.Unmarshal(body, &r)
	return r, err
}
