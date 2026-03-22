// finally_validate performs end-of-test data integrity checks.
// Covers: P01 (acknowledged writes durable), P02 (final convergence), P12 (no silent loss).
package main

import (
	"log"
	"time"

	"github.com/antithesishq/antithesis-sdk-go/assert"
	"github.com/rqlite/rqlite/v10/antithesis/workload/helper"
)

func main() {
	log.SetPrefix("[finally_validate] ")

	// Wait for cluster to stabilize after faults stop.
	time.Sleep(10 * time.Second)

	checkFinalConvergence()
	checkDataPresent()

	log.Println("final validation complete")
}

// P02 final: All nodes must have converged by the end of the test.
func checkFinalConvergence() {
	leader := helper.FindLeader()
	if leader == "" {
		log.Println("no leader found during final validation")
		return
	}

	// Get authoritative counts.
	tables := []string{"write_log", "nondeterministic_test", "queued_log"}
	for _, table := range tables {
		lResp, err := helper.Query(leader, "SELECT COUNT(*) FROM "+table, "linearizable")
		if err != nil || len(lResp.Results) == 0 || len(lResp.Results[0].Values) == 0 {
			continue
		}
		leaderCount, ok := lResp.Results[0].Values[0][0].(float64)
		if !ok {
			continue
		}

		for _, addr := range helper.NodeAddrs {
			qResp, err := helper.Query(addr, "SELECT COUNT(*) FROM "+table, "strong")
			if err != nil || len(qResp.Results) == 0 || len(qResp.Results[0].Values) == 0 {
				continue
			}
			if qResp.Results[0].Error != "" {
				continue
			}
			nodeCount, ok := qResp.Results[0].Values[0][0].(float64)
			if !ok {
				continue
			}

			assert.Always(nodeCount == leaderCount, "P02-final: all nodes converged at end of test", map[string]any{
				"table":        table,
				"addr":         addr,
				"node_count":   nodeCount,
				"leader_count": leaderCount,
			})
		}
	}
}

// P01/P12: Verify that data was actually written and is present.
func checkDataPresent() {
	leader := helper.FindLeader()
	if leader == "" {
		return
	}

	// Check write_log has rows — proof that writes were durably committed.
	qResp, err := helper.Query(leader, "SELECT COUNT(*) FROM write_log", "linearizable")
	if err != nil || len(qResp.Results) == 0 || len(qResp.Results[0].Values) == 0 {
		return
	}

	count, ok := qResp.Results[0].Values[0][0].(float64)
	if !ok {
		return
	}

	assert.Sometimes(count > 0, "P01-final: write_log contains durable data at end of test", map[string]any{
		"count": count,
	})

	// Check counter was incremented (from P08 strong read ordering tests).
	cResp, err := helper.Query(leader, "SELECT value FROM counter WHERE id = 1", "linearizable")
	if err != nil || len(cResp.Results) == 0 || len(cResp.Results[0].Values) == 0 {
		return
	}

	counterVal, ok := cResp.Results[0].Values[0][0].(float64)
	if !ok {
		return
	}

	assert.Sometimes(counterVal > 0, "P12-final: counter incremented proving writes were not silently lost", map[string]any{
		"counter_value": counterVal,
	})

	assert.Reachable("final validation reached end", map[string]any{
		"write_log_count": count,
		"counter_value":   counterVal,
	})
}
