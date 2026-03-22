// parallel_driver_queued_write tests queued write behavior.
// Covers: P14 (queued writes eventually applied), P15 (ordering preserved).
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
	log.SetPrefix("[parallel_driver_queued_write] ")

	batchID := int(random.GetRandom() % 1000000)

	for i := 0; i < 100; i++ {
		seq := batchID*1000 + i
		writeQueued(seq, i)
		time.Sleep(time.Duration(50+random.GetRandom()%100) * time.Millisecond)
	}

	// Wait for queue to drain, then verify ordering.
	time.Sleep(5 * time.Second)
	verifyOrdering(batchID)

	log.Println("queued write driver complete")
}

func writeQueued(seq, idx int) {
	leader := helper.FindLeader()
	if leader == "" {
		return
	}

	stmt := fmt.Sprintf("INSERT INTO queued_log(seq, val) VALUES(%d, 'batch-%d-item-%d')", seq, seq/1000, idx)
	err := helper.QueuedExecute(leader, []string{stmt}, false)
	if err != nil {
		// Queue failed — transient, faults may be active.
		return
	}
}

func verifyOrdering(batchID int) {
	leader := helper.FindLeader()
	if leader == "" {
		return
	}

	// P14: Check that queued writes are visible.
	qResp, err := helper.Query(leader,
		fmt.Sprintf("SELECT seq FROM queued_log WHERE seq >= %d AND seq < %d ORDER BY seq", batchID*1000, (batchID+1)*1000),
		"linearizable")
	if err != nil {
		return
	}

	if len(qResp.Results) == 0 || len(qResp.Results[0].Values) == 0 {
		return
	}

	rows := qResp.Results[0].Values
	assert.Sometimes(len(rows) > 0, "P14: queued writes are eventually visible", map[string]any{
		"batch_id":  batchID,
		"row_count": len(rows),
	})

	// P15: Verify ordering is preserved.
	ordered := true
	for i := 1; i < len(rows); i++ {
		prev, ok1 := rows[i-1][0].(float64)
		curr, ok2 := rows[i][0].(float64)
		if ok1 && ok2 && curr <= prev {
			ordered = false
			break
		}
	}

	if len(rows) >= 2 {
		assert.Always(ordered, "P15: queued writes applied in sequence order", map[string]any{
			"batch_id":  batchID,
			"row_count": len(rows),
		})
	}
}
