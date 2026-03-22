// parallel_driver_write continuously writes to rqlite and tracks acknowledged writes.
// Covers: P01 (write durability), P03 (nondeterministic rewriting), P12 (no silent loss).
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
	log.SetPrefix("[parallel_driver_write] ")

	for i := 0; i < 200; i++ {
		writeAndVerify(i)
		writeNondeterministic(i)
		time.Sleep(time.Duration(50+random.GetRandom()%200) * time.Millisecond)
	}
	log.Println("write driver complete")
}

func writeAndVerify(iteration int) {
	leader := helper.FindLeader()
	if leader == "" {
		return // cluster unavailable, faults in progress
	}

	val := fmt.Sprintf("write-%d-%d", time.Now().UnixNano(), iteration)
	stmt := fmt.Sprintf("INSERT INTO write_log(val) VALUES('%s')", val)

	resp, err := helper.Execute(leader, []string{stmt}, "")
	if err != nil {
		// P12: Write failed with error — this is acceptable, not a silent loss.
		return
	}

	if len(resp.Results) > 0 && resp.Results[0].Error != "" {
		// Write returned error in results — also acceptable.
		return
	}

	// P01: Write was acknowledged. Verify via linearizable read.
	qResp, err := helper.Query(leader, fmt.Sprintf("SELECT val FROM write_log WHERE val='%s'", val), "linearizable")
	if err != nil {
		// Transient failure during read — can't verify right now.
		return
	}

	if len(qResp.Results) > 0 && len(qResp.Results[0].Values) > 0 {
		assert.Always(true, "P01: acknowledged write is readable via linearizable read", map[string]any{
			"val": val,
		})
	} else {
		assert.Always(false, "P01: acknowledged write is readable via linearizable read", map[string]any{
			"val":     val,
			"missing": true,
		})
	}
}

func writeNondeterministic(iteration int) {
	leader := helper.FindLeader()
	if leader == "" {
		return
	}

	// P03: Insert using RANDOM() and datetime('now') — rqlite should rewrite these.
	stmt := fmt.Sprintf("INSERT INTO nondeterministic_test(id, rand_val, time_val) VALUES(%d, RANDOM(), datetime('now'))", iteration+1000000)
	_, err := helper.Execute(leader, []string{stmt}, "")
	if err != nil {
		return
	}

	// Query from all nodes and compare.
	var firstRand, firstTime interface{}
	allMatch := true
	checked := 0

	for _, addr := range helper.NodeAddrs {
		qResp, err := helper.Query(addr,
			fmt.Sprintf("SELECT rand_val, time_val FROM nondeterministic_test WHERE id=%d", iteration+1000000),
			"none")
		if err != nil || len(qResp.Results) == 0 || len(qResp.Results[0].Values) == 0 {
			continue
		}
		row := qResp.Results[0].Values[0]
		if checked == 0 {
			firstRand = row[0]
			firstTime = row[1]
		} else {
			if row[0] != firstRand || row[1] != firstTime {
				allMatch = false
			}
		}
		checked++
	}

	if checked >= 2 {
		assert.Always(allMatch, "P03: nondeterministic functions produce identical values across replicas", map[string]any{
			"id":      iteration + 1000000,
			"checked": checked,
		})
	}
}
