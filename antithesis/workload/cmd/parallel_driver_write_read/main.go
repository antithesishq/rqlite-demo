// parallel_driver_write_read exercises the core write + linearizable read-back
// cycle. Covers properties P1, P5, P11, P15.
package main

import (
	"fmt"
	"math/rand"
	"os"
	"time"

	"github.com/antithesishq/antithesis-sdk-go/assert"
	antirandom "github.com/antithesishq/antithesis-sdk-go/random"

	"rqlite-antithesis-workload/internal/rqlclient"
)

func main() {
	client := rqlclient.New()
	rng := rand.New(antirandom.Source())

	leader, err := client.FindLeader()
	if err != nil {
		// No leader — cluster may be electing. Graceful exit.
		fmt.Fprintf(os.Stderr, "no leader: %v\n", err)
		os.Exit(0)
	}

	// Generate a unique key and value
	key := fmt.Sprintf("wr-%d-%d", time.Now().UnixNano(), rng.Int63())
	value := rng.Intn(1_000_000)

	// --- Write ---
	writeStmt := fmt.Sprintf(
		"INSERT INTO test_kv(key, value, writer) VALUES('%s', %d, 'write_read')", key, value)
	resp, status, err := client.Execute(leader, []string{writeStmt})
	if err != nil {
		// Network error during write — not a property violation
		fmt.Fprintf(os.Stderr, "write network error: %v\n", err)
		os.Exit(0)
	}

	// P15: non-200 means the write was not silently accepted
	if status != 200 {
		fmt.Fprintf(os.Stderr, "write returned HTTP %d\n", status)
		os.Exit(0)
	}
	if len(resp.Results) > 0 && resp.Results[0].Error != "" {
		fmt.Fprintf(os.Stderr, "write error in result: %s\n", resp.Results[0].Error)
		os.Exit(0)
	}

	// Write was acknowledged — log it for eventually_data_integrity
	logWrite(key, value)

	// --- P1/P5: Linearizable read-back must see the acknowledged write ---
	readStmt := fmt.Sprintf("SELECT value FROM test_kv WHERE key='%s'", key)
	qResp, qStatus, err := client.Query(leader, []string{readStmt}, "level=linearizable")
	if err != nil {
		fmt.Fprintf(os.Stderr, "linearizable read network error: %v\n", err)
		os.Exit(0)
	}
	if qStatus != 200 {
		// Read failed (e.g., leadership change) — not a property violation for the write
		fmt.Fprintf(os.Stderr, "linearizable read HTTP %d\n", qStatus)
		os.Exit(0)
	}
	if len(qResp.Results) > 0 && qResp.Results[0].Error == "" {
		rows := qResp.Results[0].Values
		assert.Always(len(rows) == 1,
			"acknowledged write is readable via linearizable read", map[string]any{
				"key": key, "value": value, "num_rows": len(rows),
			})

		if len(rows) == 1 && len(rows[0]) > 0 {
			readVal := rqlclient.ToInt(rows[0][0])
			assert.Always(readVal == value,
				"linearizable read returns correct value for acknowledged write", map[string]any{
					"key": key, "expected": value, "got": readVal,
				})
		}
	}

	// --- P5: Monotonic counter for linearizability check ---
	incrResp, incrStatus, err := client.Execute(leader,
		[]string{"UPDATE test_counter SET value = value + 1 WHERE name = 'monotonic'"})
	if err == nil && incrStatus == 200 && len(incrResp.Results) > 0 && incrResp.Results[0].Error == "" {
		ctrResp, ctrStatus, err := client.Query(leader,
			[]string{"SELECT value FROM test_counter WHERE name = 'monotonic'"},
			"level=linearizable")
		if err == nil && ctrStatus == 200 &&
			len(ctrResp.Results) > 0 && len(ctrResp.Results[0].Values) > 0 {
			ctrVal := rqlclient.ToInt(ctrResp.Results[0].Values[0][0])
			assert.AlwaysGreaterThanOrEqualTo(int64(ctrVal), int64(1),
				"linearizable read sees monotonic counter at least 1", map[string]any{
					"counter_value": ctrVal,
				})
		}
	}

	fmt.Printf("write_read: key=%s value=%d\n", key, value)
}

func logWrite(key string, value int) {
	f, err := os.OpenFile("/tmp/antithesis-workload/writes.log",
		os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s=%d\n", key, value)
}
