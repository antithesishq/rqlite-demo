// anytime_leader_safety checks the at-most-one-leader-per-term invariant (P8).
// Runs during faults — must handle network errors gracefully.
package main

import (
	"fmt"
	"os"

	"github.com/antithesishq/antithesis-sdk-go/assert"

	"rqlite-antithesis-workload/internal/rqlclient"
)

func main() {
	client := rqlclient.New()

	// Collect leadership claims from all reachable nodes
	type claim struct {
		node  string
		state string
		term  uint64
	}
	var claims []claim

	for _, node := range rqlclient.AllNodes {
		s, err := client.GetStatus(node)
		if err != nil {
			// Node unreachable — skip
			continue
		}
		claims = append(claims, claim{
			node:  node,
			state: s.Store.Raft.State,
			term:  s.Store.Raft.Term,
		})
	}

	if len(claims) < 2 {
		// Not enough nodes reachable to check the invariant
		fmt.Fprintf(os.Stderr, "only %d nodes reachable, skipping leader safety check\n", len(claims))
		os.Exit(0)
	}

	// P8: At most one leader per term
	// Group leaders by term
	leadersByTerm := make(map[uint64][]string)
	for _, c := range claims {
		if c.state == "Leader" {
			leadersByTerm[c.term] = append(leadersByTerm[c.term], c.node)
		}
	}

	for term, leaders := range leadersByTerm {
		assert.Always(len(leaders) <= 1,
			"at most one leader per Raft term", map[string]any{
				"term":    term,
				"leaders": leaders,
				"count":   len(leaders),
			})
	}

	// Also check: no two nodes both claim to be Leader (even across different terms,
	// this is still unusual and worth flagging as a reachability marker)
	totalLeaders := 0
	for _, c := range claims {
		if c.state == "Leader" {
			totalLeaders++
		}
	}
	if totalLeaders == 1 {
		assert.Reachable("exactly one leader observed in cluster", map[string]any{
			"claims": len(claims),
		})
	}

	fmt.Printf("leader_safety: %d claims, leaders_by_term=%v\n", len(claims), leadersByTerm)
}
