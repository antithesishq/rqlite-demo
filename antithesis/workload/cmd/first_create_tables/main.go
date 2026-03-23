// first_create_tables creates the test tables used by other test commands.
// Runs once at the start of each timeline.
package main

import (
	"fmt"
	"os"
	"time"

	"github.com/antithesishq/antithesis-sdk-go/assert"

	"rqlite-antithesis-workload/internal/rqlclient"
)

func main() {
	client := rqlclient.New()

	// Allow the cluster a moment to stabilize after setup_complete
	time.Sleep(2 * time.Second)

	leader, err := client.FindLeader()
	if err != nil {
		fmt.Fprintf(os.Stderr, "no leader available for table creation: %v\n", err)
		os.Exit(1)
	}

	stmts := []string{
		"CREATE TABLE IF NOT EXISTS test_kv (key TEXT PRIMARY KEY, value INTEGER NOT NULL, writer TEXT NOT NULL)",
		"CREATE TABLE IF NOT EXISTS test_random (id INTEGER PRIMARY KEY AUTOINCREMENT, rand_val REAL, time_val TEXT)",
		"CREATE TABLE IF NOT EXISTS test_counter (name TEXT PRIMARY KEY, value INTEGER NOT NULL DEFAULT 0)",
		"INSERT OR IGNORE INTO test_counter(name, value) VALUES('monotonic', 0)",
	}

	resp, status, err := client.Execute(leader, stmts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "table creation failed: %v\n", err)
		os.Exit(1)
	}

	assert.Always(status == 200, "table creation returns HTTP 200", map[string]any{
		"status": status,
	})

	for i, r := range resp.Results {
		assert.Always(r.Error == "", "table creation statement succeeds without error", map[string]any{
			"stmt_index": i,
			"error":      r.Error,
		})
	}

	// Create shared state directory for cross-command communication
	os.MkdirAll("/tmp/antithesis-workload", 0755)

	fmt.Println("tables created successfully")
}
