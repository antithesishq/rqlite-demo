// eventually_data_integrity verifies that all acknowledged writes are still
// present after faults are paused (P1, P11).
package main

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/antithesishq/antithesis-sdk-go/assert"

	"rqlite-antithesis-workload/internal/rqlclient"
)

func main() {
	client := rqlclient.New()

	// Faults are paused — wait for replication to settle
	time.Sleep(5 * time.Second)

	leader, err := client.FindLeader()
	if err != nil {
		fmt.Fprintf(os.Stderr, "no leader for data integrity check: %v\n", err)
		os.Exit(0)
	}

	// Read the write log maintained by parallel_driver_write_read
	writes := loadWriteLog()
	if len(writes) == 0 {
		fmt.Println("no acknowledged writes to verify")
		os.Exit(0)
	}

	// Sample up to 100 writes to verify (avoid huge queries)
	sample := writes
	if len(sample) > 100 {
		// Take the last 100 (most recent)
		sample = sample[len(sample)-100:]
	}

	missing := 0
	checked := 0
	for _, w := range sample {
		readStmt := fmt.Sprintf("SELECT value FROM test_kv WHERE key='%s'", w.key)
		resp, status, err := client.Query(leader, []string{readStmt}, "level=linearizable")
		if err != nil || status != 200 {
			continue
		}
		if len(resp.Results) == 0 || resp.Results[0].Error != "" {
			continue
		}
		checked++
		rows := resp.Results[0].Values
		if len(rows) == 0 {
			missing++
			assert.Unreachable("acknowledged write missing after crash-recovery", map[string]any{
				"key":      w.key,
				"expected": w.value,
			})
		} else {
			readVal := rqlclient.ToInt(rows[0][0])
			assert.Always(readVal == w.value,
				"acknowledged write has correct value after recovery", map[string]any{
					"key":      w.key,
					"expected": w.value,
					"got":      readVal,
				})
		}
	}

	if checked > 0 && missing == 0 {
		assert.Reachable("all sampled acknowledged writes verified present",
			map[string]any{"checked": checked, "total_logged": len(writes)})
	}

	fmt.Printf("data_integrity: checked=%d missing=%d total=%d\n", checked, missing, len(writes))
}

type writeEntry struct {
	key   string
	value int
}

func loadWriteLog() []writeEntry {
	f, err := os.Open("/tmp/antithesis-workload/writes.log")
	if err != nil {
		return nil
	}
	defer f.Close()

	var entries []writeEntry
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		val, err := strconv.Atoi(parts[1])
		if err != nil {
			continue
		}
		entries = append(entries, writeEntry{key: parts[0], value: val})
	}
	return entries
}
