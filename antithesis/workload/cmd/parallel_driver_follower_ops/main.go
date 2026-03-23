// parallel_driver_follower_ops exercises follower forwarding (P14) and queued
// writes (P12).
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

	follower, err := client.FindFollower()
	if err != nil {
		fmt.Fprintf(os.Stderr, "no follower: %v\n", err)
		os.Exit(0)
	}

	leader, err := client.FindLeader()
	if err != nil {
		fmt.Fprintf(os.Stderr, "no leader: %v\n", err)
		os.Exit(0)
	}

	// --- P14: Write via follower (forwarded to leader) ---
	key := fmt.Sprintf("ff-%d-%d", time.Now().UnixNano(), rng.Int63())
	value := rng.Intn(1_000_000)
	writeStmt := fmt.Sprintf(
		"INSERT INTO test_kv(key, value, writer) VALUES('%s', %d, 'follower_forward')", key, value)

	fResp, fStatus, err := client.Execute(follower, []string{writeStmt})
	if err != nil {
		fmt.Fprintf(os.Stderr, "follower write network error: %v\n", err)
		os.Exit(0)
	}

	if fStatus == 200 && len(fResp.Results) > 0 && fResp.Results[0].Error == "" {
		// Follower-forwarded write succeeded — verify via leader
		readStmt := fmt.Sprintf("SELECT value FROM test_kv WHERE key='%s'", key)
		lResp, lStatus, err := client.Query(leader, []string{readStmt}, "level=linearizable")
		if err == nil && lStatus == 200 &&
			len(lResp.Results) > 0 && len(lResp.Results[0].Values) > 0 {
			readVal := rqlclient.ToInt(lResp.Results[0].Values[0][0])
			assert.Always(readVal == value,
				"follower-forwarded write produces correct result on leader", map[string]any{
					"key": key, "expected": value, "got": readVal,
					"follower": follower,
				})
		}
	}

	// --- P12: Queued write ---
	qKey := fmt.Sprintf("q-%d-%d", time.Now().UnixNano(), rng.Int63())
	qValue := rng.Intn(1_000_000)
	qStmt := fmt.Sprintf(
		"INSERT INTO test_kv(key, value, writer) VALUES('%s', %d, 'queue')", qKey, qValue)

	_, qStatus, err := client.Execute(leader, []string{qStmt}, "queue")
	if err != nil {
		fmt.Fprintf(os.Stderr, "queued write network error: %v\n", err)
		os.Exit(0)
	}

	if qStatus == 200 {
		// Give the queue time to flush, then check if committed
		time.Sleep(3 * time.Second)
		readStmt := fmt.Sprintf("SELECT value FROM test_kv WHERE key='%s'", qKey)
		qResp, _, err := client.Query(leader, []string{readStmt}, "level=linearizable")
		if err == nil && len(qResp.Results) > 0 && len(qResp.Results[0].Values) > 0 {
			readVal := rqlclient.ToInt(qResp.Results[0].Values[0][0])
			assert.Sometimes(readVal == qValue,
				"queued write is eventually committed and readable", map[string]any{
					"key": qKey, "expected": qValue, "got": readVal,
				})
		}
	}

	fmt.Printf("follower_ops: forward_key=%s queue_key=%s\n", key, qKey)
}
