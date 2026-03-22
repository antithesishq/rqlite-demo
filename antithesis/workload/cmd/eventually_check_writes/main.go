// eventually_check_writes verifies data integrity after snapshots and recovery.
// Covers: P04 (snapshot integrity — restored state matches pre-snapshot state).
package main

import (
	"fmt"
	"log"

	"github.com/antithesishq/antithesis-sdk-go/assert"
	"github.com/rqlite/rqlite/v10/antithesis/workload/helper"
)

func main() {
	log.SetPrefix("[eventually_check_writes] ")

	checkSnapshotIntegrity()

	log.Println("write check complete")
}

// P04: After snapshot-based restore, data matches committed state.
// We verify that all nodes agree on the count and content of write_log,
// which exercises the snapshot/restore path since nodes may have been
// killed and restored from snapshots during the test.
func checkSnapshotIntegrity() {
	leader := helper.FindLeader()
	if leader == "" {
		return
	}

	// Get the authoritative count from the leader via linearizable read.
	lResp, err := helper.Query(leader, "SELECT COUNT(*) FROM write_log", "linearizable")
	if err != nil || len(lResp.Results) == 0 || len(lResp.Results[0].Values) == 0 {
		return
	}
	leaderCount, ok := lResp.Results[0].Values[0][0].(float64)
	if !ok {
		return
	}

	// Now check each node's local state via strong reads.
	for _, addr := range helper.NodeAddrs {
		qResp, err := helper.Query(addr, "SELECT COUNT(*) FROM write_log", "strong")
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

		assert.Always(nodeCount == leaderCount, "P04: node state matches leader after potential snapshot restore", map[string]any{
			"addr":         addr,
			"node_count":   nodeCount,
			"leader_count": leaderCount,
		})
	}

	// Also verify nondeterministic_test table consistency across nodes.
	lResp2, err := helper.Query(leader, "SELECT COUNT(*) FROM nondeterministic_test", "linearizable")
	if err != nil || len(lResp2.Results) == 0 || len(lResp2.Results[0].Values) == 0 {
		return
	}
	leaderNDCount, ok := lResp2.Results[0].Values[0][0].(float64)
	if !ok {
		return
	}

	for _, addr := range helper.NodeAddrs {
		qResp, err := helper.Query(addr, "SELECT COUNT(*) FROM nondeterministic_test", "strong")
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

		assert.Always(nodeCount == leaderNDCount, "P04: nondeterministic_test table consistent after snapshot restore", map[string]any{
			"addr":         addr,
			"node_count":   nodeCount,
			"leader_count": leaderNDCount,
		})
	}

	assert.Reachable("P04: snapshot integrity check completed", map[string]any{
		"write_log_count":   leaderCount,
		"nd_test_count":     leaderNDCount,
		"leader":            leader,
	})

	// Verify a sample row from write_log is consistent across all nodes.
	sampleResp, err := helper.Query(leader, "SELECT val FROM write_log ORDER BY id DESC LIMIT 1", "linearizable")
	if err != nil || len(sampleResp.Results) == 0 || len(sampleResp.Results[0].Values) == 0 {
		return
	}
	sampleVal := fmt.Sprintf("%v", sampleResp.Results[0].Values[0][0])

	for _, addr := range helper.NodeAddrs {
		qResp, err := helper.Query(addr,
			fmt.Sprintf("SELECT val FROM write_log WHERE val='%s'", sampleVal),
			"strong")
		if err != nil || len(qResp.Results) == 0 {
			continue
		}
		if qResp.Results[0].Error != "" {
			continue
		}
		found := len(qResp.Results[0].Values) > 0
		assert.Always(found, "P04: specific row present on all nodes after snapshot restore", map[string]any{
			"addr":       addr,
			"sample_val": sampleVal,
		})
	}
}
