package planner

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/sangtd05/planner/internal/store"
)

func testDBConfig(t *testing.T) store.Config {
	t.Helper()
	if raw := strings.TrimSpace(os.Getenv("PLANNER_TEST_DB")); raw != "" {
		cfg, err := store.ParseDBURL(raw)
		if err != nil {
			t.Fatalf("resolve test database: %v", err)
		}
		return cfg
	}
	if dsn := strings.TrimSpace(os.Getenv("PLANNER_TEST_DSN")); dsn != "" {
		return store.ConfigFromDSN(dsn)
	}
	t.Skip("PLANNER_TEST_DB and PLANNER_TEST_DSN not set")
	return store.Config{}
}

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	cfg := testDBConfig(t)
	st, err := store.Open(context.Background(), cfg)
	if err != nil {
		t.Fatalf("openStore: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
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
