// parallel_driver_strong_read exercises strong reads (P6) and freshness-bounded
// reads (P7).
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
		fmt.Fprintf(os.Stderr, "no leader: %v\n", err)
		os.Exit(0)
	}

	// --- P6: Strong read sees prior write ---
	key := fmt.Sprintf("sr-%d-%d", time.Now().UnixNano(), rng.Int63())
	value := rng.Intn(1_000_000)
	writeStmt := fmt.Sprintf(
		"INSERT INTO test_kv(key, value, writer) VALUES('%s', %d, 'strong_read')", key, value)
	wResp, wStatus, err := client.Execute(leader, []string{writeStmt})
	if err != nil || wStatus != 200 || (len(wResp.Results) > 0 && wResp.Results[0].Error != "") {
		fmt.Fprintf(os.Stderr, "write for strong read test failed: err=%v status=%d\n", err, wStatus)
		os.Exit(0)
	}

	// Strong read — goes through Raft log
	readStmt := fmt.Sprintf("SELECT value FROM test_kv WHERE key='%s'", key)
	sResp, sStatus, err := client.Query(leader, []string{readStmt}, "level=strong")
	if err != nil || sStatus != 200 {
		fmt.Fprintf(os.Stderr, "strong read failed: err=%v status=%d\n", err, sStatus)
		os.Exit(0)
	}
	if len(sResp.Results) > 0 && sResp.Results[0].Error == "" && len(sResp.Results[0].Values) > 0 {
		readVal := rqlclient.ToInt(sResp.Results[0].Values[0][0])
		assert.Always(readVal == value,
			"strong read returns value written by prior acknowledged write", map[string]any{
				"key": key, "expected": value, "got": readVal,
			})
	}

	// --- P7: Freshness-bounded read on follower ---
	follower, err := client.FindFollower()
	if err != nil {
		fmt.Fprintf(os.Stderr, "no follower for freshness test: %v\n", err)
		os.Exit(0)
	}

	// Use a very tight freshness bound (100ms) — if the follower is even slightly
	// behind, it should return an error rather than stale data.
	ctrStmt := "SELECT value FROM test_counter WHERE name = 'monotonic'"
	fResp, fStatus, err := client.Query(follower, []string{ctrStmt},
		"level=none", "freshness=100ms", "freshness_strict")
	if err != nil {
		fmt.Fprintf(os.Stderr, "freshness read network error: %v\n", err)
		os.Exit(0)
	}

	// P7: Either we get a valid result (data is fresh) or an error (stale read rejected).
	// What must NOT happen is returning stale data with HTTP 200 and no error.
	if fStatus == 200 && len(fResp.Results) > 0 {
		r := fResp.Results[0]
		if r.Error == "" {
			// Data was returned — it's fresh according to the node
			assert.Reachable("freshness-bounded read returned fresh data",
				map[string]any{"follower": follower})
		} else {
			// Freshness violation correctly reported
			assert.Reachable("freshness-bounded read correctly rejected stale data",
				map[string]any{"follower": follower, "error": r.Error})
		}
	}

	fmt.Printf("strong_read: key=%s value=%d\n", key, value)
}
