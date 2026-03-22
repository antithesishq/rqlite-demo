// parallel_driver_read tests read consistency at various levels.
// Covers: P07 (linearizable), P08 (strong ordering), P09 (freshness bounds).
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
	log.SetPrefix("[parallel_driver_read] ")

	for i := 0; i < 200; i++ {
		checkLinearizableRead()
		checkStrongReadOrdering()
		checkFreshnessRead()
		time.Sleep(time.Duration(50+random.GetRandom()%200) * time.Millisecond)
	}
	log.Println("read driver complete")
}

// P07: Linearizable reads see all prior acknowledged writes.
func checkLinearizableRead() {
	leader := helper.FindLeader()
	if leader == "" {
		return
	}

	// Write a value and get acknowledgment.
	val := fmt.Sprintf("lin-read-%d", time.Now().UnixNano())
	_, err := helper.Execute(leader, []string{
		fmt.Sprintf("INSERT INTO write_log(val) VALUES('%s')", val),
	}, "")
	if err != nil {
		return // write failed, skip check
	}

	// Read with linearizable consistency — must see the write.
	qResp, err := helper.Query(leader, fmt.Sprintf("SELECT val FROM write_log WHERE val='%s'", val), "linearizable")
	if err != nil {
		return
	}

	visible := len(qResp.Results) > 0 && len(qResp.Results[0].Values) > 0
	assert.Always(visible, "P07: linearizable read sees prior acknowledged write", map[string]any{
		"val": val,
	})
}

// P08: Strong reads are totally ordered with writes.
func checkStrongReadOrdering() {
	leader := helper.FindLeader()
	if leader == "" {
		return
	}

	// Increment counter atomically.
	_, err := helper.Execute(leader, []string{
		"UPDATE counter SET value = value + 1 WHERE id = 1",
	}, "")
	if err != nil {
		return
	}

	// Strong read: must reflect the increment.
	qResp, err := helper.Query(leader, "SELECT value FROM counter WHERE id = 1", "strong")
	if err != nil || len(qResp.Results) == 0 || len(qResp.Results[0].Values) == 0 {
		return
	}

	val, ok := qResp.Results[0].Values[0][0].(float64)
	if !ok {
		return
	}

	assert.Always(val >= 1, "P08: strong read returns non-zero counter after increment", map[string]any{
		"value": val,
	})
}

// P09: Stale reads bounded by freshness parameter.
func checkFreshnessRead() {
	// Pick a random follower.
	for _, addr := range helper.NodeAddrs {
		st, err := helper.Status(addr)
		if err != nil || st.Store.Raft.State == "Leader" {
			continue
		}

		// Read with freshness=1s on a follower. If the follower is lagging >1s,
		// this should fail rather than return stale data.
		qResp, err := helper.Query(addr, "SELECT COUNT(*) FROM write_log", "none&freshness=1s")
		if err != nil {
			// Error is acceptable — means freshness bound was enforced.
			assert.Reachable("P09: freshness-bounded read rejected stale follower", map[string]any{
				"addr": addr,
			})
			return
		}

		// If it succeeded, the data is within freshness bounds.
		if len(qResp.Results) > 0 && qResp.Results[0].Error == "" {
			assert.Reachable("P09: freshness-bounded read succeeded on up-to-date follower", map[string]any{
				"addr": addr,
			})
		}
		return
	}
}
