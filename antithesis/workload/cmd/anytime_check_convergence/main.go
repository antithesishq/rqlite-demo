// anytime_check_convergence verifies replica convergence.
// Covers: P02 (replica convergence after partition heals).
package main

import (
	"log"

	"github.com/antithesishq/antithesis-sdk-go/assert"
	"github.com/rqlite/rqlite/v10/antithesis/workload/helper"
)

func main() {
	log.SetPrefix("[anytime_check_convergence] ")

	checkReplicaConvergence()

	log.Println("convergence check complete")
}

// P02: All replicas eventually converge to the same state.
func checkReplicaConvergence() {
	// Query the write_log count from all nodes using level=none (local reads).
	var counts []float64
	var addrs []string

	for _, addr := range helper.NodeAddrs {
		qResp, err := helper.Query(addr, "SELECT COUNT(*) FROM write_log", "none")
		if err != nil || len(qResp.Results) == 0 || len(qResp.Results[0].Values) == 0 {
			continue
		}
		if qResp.Results[0].Error != "" {
			continue
		}
		val, ok := qResp.Results[0].Values[0][0].(float64)
		if !ok {
			continue
		}
		counts = append(counts, val)
		addrs = append(addrs, addr)
	}

	if len(counts) < 2 {
		return
	}

	allMatch := true
	for i := 1; i < len(counts); i++ {
		if counts[i] != counts[0] {
			allMatch = false
			break
		}
	}

	// Sometimes: replicas eventually converge. During partitions or catch-up they may differ.
	assert.Sometimes(allMatch, "P02: all replicas return identical row counts", map[string]any{
		"addrs":  addrs,
		"counts": counts,
	})
}
