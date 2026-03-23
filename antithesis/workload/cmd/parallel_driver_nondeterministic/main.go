// parallel_driver_nondeterministic verifies that RANDOM() and datetime('now')
// produce identical results across all replicas (property P3).
package main

import (
	"fmt"
	"os"

	"github.com/antithesishq/antithesis-sdk-go/assert"

	"rqlite-antithesis-workload/internal/rqlclient"
)

func main() {
	client := rqlclient.New()

	leader, err := client.FindLeader()
	if err != nil {
		fmt.Fprintf(os.Stderr, "no leader: %v\n", err)
		os.Exit(0)
	}

	// Insert a row using RANDOM() and datetime('now') — these should be
	// rewritten by the SQL processor before Raft log entry.
	stmt := "INSERT INTO test_random(rand_val, time_val) VALUES(RANDOM(), datetime('now'))"
	resp, status, err := client.Execute(leader, []string{stmt})
	if err != nil || status != 200 {
		fmt.Fprintf(os.Stderr, "nondeterministic write failed: err=%v status=%d\n", err, status)
		os.Exit(0)
	}
	if len(resp.Results) > 0 && resp.Results[0].Error != "" {
		fmt.Fprintf(os.Stderr, "nondeterministic write error: %s\n", resp.Results[0].Error)
		os.Exit(0)
	}

	// Get the last inserted ID
	lastID := resp.Results[0].LastInsertID
	if lastID == 0 {
		fmt.Fprintf(os.Stderr, "no last_insert_id returned\n")
		os.Exit(0)
	}

	// Read the inserted row from the leader with strong consistency
	readStmt := fmt.Sprintf(
		"SELECT rand_val, time_val FROM test_random WHERE id = %d", lastID)
	leaderResp, _, err := client.Query(leader, []string{readStmt}, "level=strong")
	if err != nil || len(leaderResp.Results) == 0 || len(leaderResp.Results[0].Values) == 0 {
		fmt.Fprintf(os.Stderr, "failed to read from leader: %v\n", err)
		os.Exit(0)
	}
	leaderRand := rqlclient.ToString(leaderResp.Results[0].Values[0][0])
	leaderTime := rqlclient.ToString(leaderResp.Results[0].Values[0][1])

	// Read the same row from each follower (level=none to read local replica state)
	// We pick a random follower to keep exploration diverse.
	follower, err := client.FindFollower()
	if err != nil {
		fmt.Fprintf(os.Stderr, "no follower: %v\n", err)
		os.Exit(0)
	}
	followerResp, fStatus, err := client.Query(follower, []string{readStmt}, "level=none")
	if err != nil || fStatus != 200 {
		// Follower may not have replicated yet — not a violation
		fmt.Fprintf(os.Stderr, "follower read failed: err=%v status=%d\n", err, fStatus)
		os.Exit(0)
	}
	if len(followerResp.Results) == 0 || len(followerResp.Results[0].Values) == 0 {
		// Row hasn't replicated yet
		fmt.Fprintf(os.Stderr, "row %d not yet on follower %s\n", lastID, follower)
		os.Exit(0)
	}

	followerRand := rqlclient.ToString(followerResp.Results[0].Values[0][0])
	followerTime := rqlclient.ToString(followerResp.Results[0].Values[0][1])

	// P3: RANDOM() and datetime('now') must produce identical values on all replicas
	assert.Always(leaderRand == followerRand,
		"RANDOM() produces identical results across replicas", map[string]any{
			"id":             lastID,
			"leader_rand":    leaderRand,
			"follower_rand":  followerRand,
			"follower":       follower,
		})

	assert.Always(leaderTime == followerTime,
		"datetime('now') produces identical results across replicas", map[string]any{
			"id":             lastID,
			"leader_time":    leaderTime,
			"follower_time":  followerTime,
			"follower":       follower,
		})

	fmt.Printf("nondeterministic: id=%d rand=%s time=%s\n", lastID, leaderRand, leaderTime)
}
