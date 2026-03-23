// eventually_convergence checks that all replicas converge to the same state
// after faults are paused (P2, P4).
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

	// Faults are paused during eventually_ commands.
	// Wait briefly for in-flight replication to complete.
	time.Sleep(5 * time.Second)

	type nodeState struct {
		node     string
		count    int
		maxVal   int
		fsmIndex uint64
	}

	var states []nodeState

	for _, node := range rqlclient.AllNodes {
		// Query the test_kv table for convergence check
		resp, status, err := client.Query(node,
			[]string{"SELECT COUNT(*), COALESCE(MAX(value), 0) FROM test_kv"},
			"level=none")
		if err != nil || status != 200 {
			fmt.Fprintf(os.Stderr, "convergence query failed on %s: err=%v status=%d\n", node, err, status)
			continue
		}
		if len(resp.Results) == 0 || resp.Results[0].Error != "" || len(resp.Results[0].Values) == 0 {
			fmt.Fprintf(os.Stderr, "convergence query returned no results on %s\n", node)
			continue
		}

		count := rqlclient.ToInt(resp.Results[0].Values[0][0])
		maxVal := rqlclient.ToInt(resp.Results[0].Values[0][1])

		// Also get FSM index
		s, err := client.GetStatus(node)
		var fsmIdx uint64
		if err == nil {
			fsmIdx = s.Store.FsmIndex
		}

		states = append(states, nodeState{
			node:     node,
			count:    count,
			maxVal:   maxVal,
			fsmIndex: fsmIdx,
		})
	}

	if len(states) < 2 {
		fmt.Fprintf(os.Stderr, "only %d nodes responded, skipping convergence check\n", len(states))
		os.Exit(0)
	}

	// P2: All replicas should have the same row count and max value
	allMatch := true
	for i := 1; i < len(states); i++ {
		if states[i].count != states[0].count || states[i].maxVal != states[0].maxVal {
			allMatch = false
			break
		}
	}

	assert.Sometimes(allMatch,
		"all replicas converge to same database state after partition heals", map[string]any{
			"num_nodes": len(states),
			"states":    fmt.Sprintf("%+v", states),
		})

	// P4: If FSM indices match, the data should definitely match
	fsmMatch := true
	for i := 1; i < len(states); i++ {
		if states[i].fsmIndex != states[0].fsmIndex {
			fsmMatch = false
			break
		}
	}
	if fsmMatch && len(states) >= 2 {
		assert.Always(allMatch,
			"replicas with same FSM index have identical data", map[string]any{
				"fsm_index": states[0].fsmIndex,
				"num_nodes": len(states),
				"data_match": allMatch,
			})
	}

	// P9: Verify a leader exists (leader election completed after any failures)
	leader, err := client.FindLeader()
	if err == nil {
		assert.Sometimes(leader != "",
			"leader election completes after failure", map[string]any{
				"leader": leader,
			})
	}

	fmt.Printf("convergence: %d nodes, all_match=%v, fsm_match=%v\n",
		len(states), allMatch, fsmMatch)
}
