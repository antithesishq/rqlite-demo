// first_init creates the test tables needed by all other test commands.
package main

import (
	"log"
	"time"

	"github.com/antithesishq/antithesis-sdk-go/assert"
	"github.com/rqlite/rqlite/v10/antithesis/workload/helper"
)

func main() {
	log.SetPrefix("[first_init] ")

	// Wait for a leader to be available.
	var leader string
	for i := 0; i < 60; i++ {
		leader = helper.FindLeader()
		if leader != "" {
			break
		}
		time.Sleep(1 * time.Second)
	}
	if leader == "" {
		log.Fatal("no leader found after 60 seconds")
	}

	stmts := []string{
		// P01, P12: Write durability tracking table.
		"CREATE TABLE IF NOT EXISTS write_log (id INTEGER PRIMARY KEY, val TEXT NOT NULL, ts TEXT DEFAULT(datetime('now')))",
		// P03: Non-deterministic function rewriting test table.
		"CREATE TABLE IF NOT EXISTS nondeterministic_test (id INTEGER PRIMARY KEY, rand_val INTEGER, time_val TEXT)",
		// P08: Monotonic counter for strong read ordering.
		"CREATE TABLE IF NOT EXISTS counter (id INTEGER PRIMARY KEY, value INTEGER NOT NULL)",
		"INSERT OR IGNORE INTO counter(id, value) VALUES(1, 0)",
		// P14, P15: Queued write tracking table.
		"CREATE TABLE IF NOT EXISTS queued_log (id INTEGER PRIMARY KEY, seq INTEGER NOT NULL, val TEXT NOT NULL)",
	}

	_, err := helper.Execute(leader, stmts, "")
	if err != nil {
		log.Fatalf("failed to create test tables: %v", err)
	}

	assert.Reachable("test tables initialized", map[string]any{"leader": leader})
	log.Println("test tables created successfully")
}
