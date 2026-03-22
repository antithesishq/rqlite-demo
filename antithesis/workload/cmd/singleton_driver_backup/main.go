// singleton_driver_backup tests concurrent backup safety.
// Covers: P23 (concurrent backup and snapshot do not corrupt state).
package main

import (
	"fmt"
	"log"
	"time"

	"github.com/antithesishq/antithesis-sdk-go/assert"
	"github.com/antithesishq/antithesis-sdk-go/random"
	"github.com/rqlite/rqlite/v10/antithesis/workload/helper"
)

func main() {
	log.SetPrefix("[singleton_driver_backup] ")

	for i := 0; i < 50; i++ {
		backupAndValidate(i)
		time.Sleep(time.Duration(200+random.GetRandom()%500) * time.Millisecond)
	}

	log.Println("backup driver complete")
}

// P23: Concurrent backup does not produce corrupt data.
func backupAndValidate(iteration int) {
	leader := helper.FindLeader()
	if leader == "" {
		return
	}

	// Write a marker so we have known state.
	marker := fmt.Sprintf("backup-marker-%d-%d", time.Now().UnixNano(), iteration)
	_, err := helper.Execute(leader, []string{
		fmt.Sprintf("INSERT INTO write_log(val) VALUES('%s')", marker),
	}, "")
	if err != nil {
		return
	}

	// Take a backup — this exercises the backup path concurrently with ongoing writes.
	data, err := helper.Backup(leader)
	if err != nil {
		// Backup failed — transient, possibly due to concurrent snapshot.
		assert.Reachable("P23: backup request failed transiently", map[string]any{
			"iteration": iteration,
			"error":     err.Error(),
		})
		return
	}

	// Validate: backup should be non-empty and look like a valid SQLite database.
	// SQLite databases start with the magic string "SQLite format 3\000".
	validSQLite := len(data) >= 16 && string(data[:16]) == "SQLite format 3\000"

	assert.Always(validSQLite, "P23: backup produces valid SQLite database", map[string]any{
		"iteration":   iteration,
		"backup_size": len(data),
	})

	if validSQLite {
		assert.Reachable("P23: successful backup obtained during active writes", map[string]any{
			"iteration":   iteration,
			"backup_size": len(data),
		})
	}
}
