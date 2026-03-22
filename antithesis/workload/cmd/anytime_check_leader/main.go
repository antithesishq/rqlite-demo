// anytime_check_leader checks the split-brain invariant and leader election liveness.
// Covers: P10 (at most one leader per term), P11 (leader election eventually completes).
package main

import (
	"log"

	"github.com/antithesishq/antithesis-sdk-go/assert"
	"github.com/rqlite/rqlite/v10/antithesis/workload/helper"
)

func main() {
	log.SetPrefix("[anytime_check_leader] ")

	checkSplitBrain()
	checkLeaderExists()

	log.Println("leader check complete")
}

// P10: At most one leader per term.
func checkSplitBrain() {
	type leaderInfo struct {
		addr string
		term uint64
	}

	var leaders []leaderInfo
	for _, addr := range helper.NodeAddrs {
		st, err := helper.Status(addr)
		if err != nil {
			continue
		}
		if st.Store.Raft.State == "Leader" {
			leaders = append(leaders, leaderInfo{
				addr: addr,
				term: st.Store.Raft.Term,
			})
		}
	}

	// Check no two leaders share the same term.
	splitBrain := false
	for i := 0; i < len(leaders); i++ {
		for j := i + 1; j < len(leaders); j++ {
			if leaders[i].term == leaders[j].term {
				splitBrain = true
			}
		}
	}

	if len(leaders) >= 1 {
		assert.Always(!splitBrain, "P10: at most one leader per Raft term", map[string]any{
			"leaders": leaders,
		})
	}
}

// P11: Leader election eventually completes.
func checkLeaderExists() {
	leaderFound := false
	for _, addr := range helper.NodeAddrs {
		st, err := helper.Status(addr)
		if err != nil {
			continue
		}
		if st.Store.Raft.State == "Leader" {
			leaderFound = true
			break
		}
	}

	assert.Sometimes(leaderFound, "P11: a leader is elected and reachable", map[string]any{
		"leader_found": leaderFound,
	})
}
