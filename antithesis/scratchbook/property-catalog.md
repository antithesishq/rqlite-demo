# Property Catalog: rqlite

## Category 1: Data Integrity Under Faults

Properties verifying that committed data survives failures and replicas stay consistent.

### P1. Acknowledged writes survive leader failover

| | |
|---|---|
| **Priority** | High |
| **Type** | Safety |
| **Property** | A write that received an HTTP 200 response is readable after any subsequent leader election. |
| **Invariant** | `Always(readback == expected, "acknowledged writes survive leader failover")` — After each successful write, read it back (with linearizable consistency) from the new leader. Every read must return the written value. Always is correct because every evaluation must pass; a single missing write is a data-loss bug. |
| **Antithesis Angle** | Inject leader crashes immediately after `raft.Apply()` returns success but before the HTTP response reaches the client. Explore timing between Raft commit and client acknowledgment. |
| **Why It Matters** | Core durability guarantee of any distributed database. rqlite's doc.go claims "every change made to the database is made to a majority of underlying SQLite files, or none at all." |

### P2. Replica convergence after partition heals

| | |
|---|---|
| **Priority** | High |
| **Type** | Liveness |
| **Property** | After a network partition heals and quorum is restored, all replicas converge to the same database state. |
| **Invariant** | `Sometimes(all_replicas_match, "replicas converge after partition heals")` — Periodically compare CRC32 checksums of the SQLite database across all nodes. The condition is "all checksums match." Sometimes is correct because convergence is a progress property: it should eventually become true, but not necessarily on every check. |
| **Antithesis Angle** | Partition minority from majority, perform writes on majority, heal partition, wait for replication catch-up. Compare database checksums. |
| **Why It Matters** | Ensures Raft replication actually delivers all committed entries to all followers. Snapshot streaming to lagging followers is a known complex area (v10.0.0 reworked this). |

### P3. Non-deterministic function rewriting consistency

| | |
|---|---|
| **Priority** | High |
| **Type** | Safety |
| **Property** | `RANDOM()` and `datetime('now')` produce identical results on all replicas for the same Raft log entry. |
| **Invariant** | `Always(leader_result == follower_result, "non-deterministic rewrites are consistent across replicas")` — After executing a statement containing `RANDOM()` or `datetime('now')`, query the result from leader and each follower (with `?level=none`). Values must match. Always is correct because divergence on any single entry means replicas are inconsistent. |
| **Antithesis Angle** | High-frequency writes with `RANDOM()` and `datetime('now')` interleaved with leader elections. Check that followers' databases match after each election. |
| **Why It Matters** | Failure to rewrite these functions before Raft log entry would cause silent replica divergence. The rewriter was updated in Nov 2024 (commit d03f44b0). |

### P4. Snapshot restore produces correct state

| | |
|---|---|
| **Priority** | Medium |
| **Type** | Safety |
| **Property** | After a snapshot restore (new node joining via snapshot), the restored node's database matches the leader's at the snapshot's Raft index. |
| **Invariant** | `Always(restored_checksum == leader_checksum, "snapshot restore produces correct state")` — When a new node joins and receives a snapshot, compare its database CRC32 with the leader's. Always is correct because every restore must be exact. |
| **Antithesis Angle** | Add a new node while the leader is under heavy write load. Force snapshot transfer by ensuring the new node is far behind. Verify data integrity after catch-up. |
| **Why It Matters** | CRC32 checksumming was added in v10.0.0 (#2488-#2528). The snapshot/restore path is complex — checkpoint WAL, swap database, update indices. |

## Category 2: Read Consistency

Properties verifying that read consistency levels deliver their documented guarantees.

### P5. Linearizable reads see latest committed write

| | |
|---|---|
| **Priority** | High |
| **Type** | Safety |
| **Property** | A linearizable read always returns data at least as fresh as the most recent acknowledged write. |
| **Invariant** | `Always(read_value >= last_written_value, "linearizable reads see latest committed write")` — Write a monotonically increasing counter, then read with `?level=linearizable`. The read value must be >= the last acknowledged write. Always is correct because linearizability must hold on every evaluation. |
| **Antithesis Angle** | Concurrent writers and linearizable readers during leader elections. The `waitForLinearizableRead()` path must handle term changes — it can auto-upgrade to STRONG. Explore the window where leadership verification succeeds but term changes before query executes. |
| **Why It Matters** | Linearizable reads use the Raft dissertation section 6.4 optimization. Correctness depends on term checking, quorum verification, and FSM index catch-up. |

### P6. Strong reads are serialized through Raft

| | |
|---|---|
| **Priority** | Medium |
| **Type** | Safety |
| **Property** | A strong read returns data that includes all writes committed before the read's Raft log entry. |
| **Invariant** | `Always(strong_read_index >= prior_write_index, "strong reads are serialized through Raft")` — Track the Raft index from each write response. A subsequent strong read must return a Raft index >= the prior write's index. Always is correct because strong reads go through the Raft log. |
| **Antithesis Angle** | Interleave strong reads with writes from multiple clients. Verify ordering even during leader transitions where strong reads must be redirected. |
| **Why It Matters** | Strong reads are the strictest consistency level. They must never return stale data. |

### P7. Stale read freshness bounds are respected

| | |
|---|---|
| **Priority** | Medium |
| **Type** | Safety |
| **Property** | A `?level=none&freshness=1s&freshness_strict` read either returns data no older than 1 second or returns `ErrStaleRead`. |
| **Invariant** | `Always(data_age <= freshness OR error == ErrStaleRead, "freshness bounds are respected")` — For each none-level read with freshness, verify the data's age via `dbModifiedTime`. Always is correct because every freshness-bounded read must honor the bound. |
| **Antithesis Angle** | Partition a follower from the leader for varying durations. Issue freshness-bounded reads on the partitioned follower. Verify it returns stale-read errors when appropriate. |
| **Why It Matters** | Freshness bounds let applications trade consistency for performance. Incorrect bounds could serve arbitrarily stale data without error. |

## Category 3: Distributed Coordination

Properties verifying Raft consensus, leader election, and cluster membership.

### P8. At most one leader per term

| | |
|---|---|
| **Priority** | High |
| **Type** | Safety |
| **Property** | At any point in time, at most one node believes it is the leader for a given Raft term. |
| **Invariant** | `Always(leaders_in_term <= 1, "at most one leader per term")` — Periodically poll all nodes' `/status` endpoint for their current term and leadership state. For each term, at most one node should claim leadership. Always is correct because split-brain is a catastrophic violation. SUT-side instrumentation recommended: instrument the Raft observer channel in `store.go` to emit `Always` on every leadership transition. |
| **Antithesis Angle** | Network partitions creating minority and majority groups. Heal and re-partition rapidly. This is Raft's core guarantee but depends on correct timeout configuration and clock behavior. |
| **Why It Matters** | Split-brain would allow conflicting writes on separate leaders, causing permanent data divergence. |

### P9. Leader election completes after failure

| | |
|---|---|
| **Priority** | High |
| **Type** | Liveness |
| **Property** | After the current leader is killed, a new leader is elected within a bounded time (election timeout * 2). |
| **Invariant** | `Sometimes(new_leader_elected, "leader election completes after failure")` — After killing the leader, poll remaining nodes for leadership. The condition is "a new leader exists." Sometimes is correct because this is a progress property. |
| **Antithesis Angle** | Kill the leader at various points: during snapshot, during write batch, during follower catch-up. Verify the cluster recovers. Explore cascading failures where the new leader also crashes. |
| **Why It Matters** | Write availability depends on having a leader. The `leader_changes_observed` stat tracks this. Recent fix for `leader_changes_dropped` (v10.0.0) suggests this path has had issues. |

### P10. Node join is idempotent

| | |
|---|---|
| **Priority** | Medium |
| **Type** | Safety |
| **Property** | Joining a node that is already a cluster member (same ID and address) succeeds without disrupting the cluster. |
| **Invariant** | `Always(cluster_healthy_after_rejoin, "node rejoin is idempotent")` — After a node restart and rejoin, verify the cluster size is unchanged and all nodes are healthy. Always is correct because every rejoin must be safe. |
| **Antithesis Angle** | Repeatedly crash and restart nodes, forcing them to rejoin. Vary timing: rejoin during leader election, during snapshot, while other nodes are also restarting. |
| **Why It Matters** | The join path handles duplicate detection (same ID+address → idempotent) and address changes (remove old, add new). Incorrect handling could corrupt the Raft configuration. |

## Category 4: Failure Recovery

Properties verifying correct behavior during and after crashes, restarts, and partial failures.

### P11. No data loss through crash-recovery cycle

| | |
|---|---|
| **Priority** | High |
| **Type** | Safety |
| **Property** | All data acknowledged as committed before a crash is present after recovery. |
| **Invariant** | `Always(all_committed_rows_present, "no data loss through crash-recovery cycle")` — Maintain a client-side log of acknowledged writes. After each node restart, verify all logged writes are readable. Always is correct because any missing committed write is data loss. |
| **Antithesis Angle** | Crash nodes at various points: during `raft.Apply()`, during snapshot, during WAL checkpoint. Restart and verify. The BoltDB fsync path is the critical durability boundary. |
| **Why It Matters** | Durability is rqlite's core value proposition over plain SQLite. The recent checkpoint truncation deadlock (v9.4.3) shows this path is fragile. |

### P12. Queued writes are eventually committed or visibly lost

| | |
|---|---|
| **Priority** | Medium |
| **Type** | Liveness |
| **Property** | A queued write (via `?queue`) is either eventually committed (readable) or the node crashes before flushing (client knows durability was not guaranteed). |
| **Invariant** | `Sometimes(queued_write_committed, "queued writes are eventually committed")` — Issue queued writes and track their sequence numbers. The condition is "a queued write becomes readable." Sometimes is correct because we're verifying the queue actually flushes under normal operation. |
| **Antithesis Angle** | Issue queued writes, then crash the leader before the batch flushes. Verify: either the writes are committed, or they are gone (no partial application). Explore batch timeout boundaries. |
| **Why It Matters** | Queued writes trade durability for throughput. Users need to understand the failure semantics. The queue's `seqMu` ensures ordering, but the durability window is real. |

### P13. Snapshot creation does not block writes indefinitely

| | |
|---|---|
| **Priority** | High |
| **Type** | Liveness |
| **Property** | Writes continue to be accepted (within ApplyTimeout) while a snapshot is in progress. |
| **Invariant** | `Sometimes(write_during_snapshot, "writes succeed during snapshot")` — Issue writes while a snapshot is being taken. The condition is "a write succeeds during a snapshot operation." Sometimes is correct because we want to verify the system doesn't deadlock. SUT-side instrumentation recommended: add `Reachable("snapshot in progress")` inside `fsmSnapshot()` and track concurrent write success. |
| **Antithesis Angle** | Trigger snapshots (via WAL size threshold or manual endpoint) under heavy write load. The `readerMu` and `snapshotCAS` locking is the critical path. Recent deadlock fix (v9.4.3 #2537) makes this a high-value regression target. |
| **Why It Matters** | The v9.4.3 deadlock in `mustTruncate` during WAL checkpoint is exactly this failure mode. |

## Category 5: Protocol Contracts

Properties verifying API behavior and inter-node protocol correctness.

### P14. Follower forwarding returns correct results

| | |
|---|---|
| **Priority** | Medium |
| **Type** | Safety |
| **Property** | A write sent to a follower (which forwards to leader) produces the same result as sending directly to the leader. |
| **Invariant** | `Always(follower_response == leader_response, "follower forwarding returns correct results")` — Send identical writes to both follower and leader. Compare results. Always is correct because forwarding must be transparent. |
| **Antithesis Angle** | Send writes to followers during leader elections. The proxy must handle stale leader addresses, ErrNotLeader retries, and leadership changes mid-forwarding. |
| **Why It Matters** | The proxy layer (`proxy/proxy.go`) is the transparency layer. Bugs here could cause silent write failures or duplicate writes. |

### P15. HTTP error codes are accurate

| | |
|---|---|
| **Priority** | Medium |
| **Type** | Safety |
| **Property** | When a write fails, the HTTP response code accurately reflects the failure (503 for leadership issues, 500 for internal errors). No silent success on failure. |
| **Invariant** | `Always(error_implies_non_200, "errors are not masked as success")` — For every request, if the store returns an error, the HTTP response must not be 200. Always is correct because error masking is a data integrity risk. The v9.4.2 bug (issue #2530) where errors returned `nil` instead of actual errors is the motivating incident. |
| **Antithesis Angle** | Inject failures at the store layer (timeouts, leadership loss) and verify the HTTP response codes. The RETURNING clause path and query timeout paths are specific regression targets. |
| **Why It Matters** | The v9.4.2 bug caused silent failures in the RETURNING clause path. Clients relying on HTTP status codes would miss errors. |

## Category 6: Resource Boundaries and Edge Cases

### P16. WAL does not grow unbounded

| | |
|---|---|
| **Priority** | Low |
| **Type** | Liveness |
| **Property** | The SQLite WAL file size is bounded — snapshots and checkpoints keep it under control. |
| **Invariant** | `Sometimes(wal_size_decreased, "WAL is periodically checkpointed")` — Monitor WAL file size. The condition is "WAL size decreased compared to a previous measurement." Sometimes is correct because this is a progress property (checkpointing should happen periodically). |
| **Antithesis Angle** | Sustained write load with snapshot threshold tuned low. Verify WAL doesn't grow monotonically. Explore: what happens if checkpoint fails repeatedly? The `SnapshotThresholdWALSize` trigger is the defense. |
| **Why It Matters** | Unbounded WAL growth would eventually exhaust disk space. Checkpoint failures are a known concern (v9.4.4 ensured checkpoint-truncate runs to completion). |

### P17. Connection pool does not leak

| | |
|---|---|
| **Priority** | Low |
| **Type** | Safety |
| **Property** | The cluster connection pool's `nOpenConns` counter accurately reflects actual open connections. |
| **Invariant** | `Always(nOpenConns >= 0, "connection pool count is non-negative")` — Monitor the atomic `nOpenConns` counter. Always is correct because a negative count indicates a double-close bug. SUT-side instrumentation recommended: add `Always` assertion in the pool's `put()` method. |
| **Antithesis Angle** | Rapid node restarts causing connection churn. Concurrent Get/Put operations with closed pools. The `channelPool.Close()` concurrent with `Get()` is a potential race. |
| **Why It Matters** | Connection leaks cause resource exhaustion in long-running clusters. The pool uses atomic operations for `nOpenConns` but the close-vs-get race window exists. |

### P18. No SQL parser panics in production

| | |
|---|---|
| **Priority** | Medium |
| **Type** | Safety |
| **Property** | The SQL parser never panics on any input — panics are caught by recovery. |
| **Invariant** | `Unreachable("SQL parser panic escaped recovery")` — Place inside the SQL parser, outside the panic recovery wrapper. If this line is reached, the recovery failed. Unreachable is correct because this state must never occur. SUT-side instrumentation required: place in the `command/sql/processor.go` panic recovery path. |
| **Antithesis Angle** | Feed malformed, oversized, and adversarial SQL through the API. The parser has had multiple panic fixes (fd71fa13, 6ebdf69e). |
| **Why It Matters** | An unrecovered parser panic would crash the entire node. The `numParserPanics` stat shows this has happened. |

## Category 7: Reachability (Search Guidance)

Properties that help Antithesis explore interesting states.

### P19. Leader election observed

| | |
|---|---|
| **Priority** | High |
| **Type** | Reachability |
| **Property** | A leader election transition is observed during the test run. |
| **Invariant** | `Reachable("leader election observed")` — Place in the Raft observer goroutine when a leadership change is detected. Reachable is correct because we want to confirm Antithesis explores leadership transitions. |
| **Antithesis Angle** | Guides Antithesis to explore post-election states, which are prerequisite for many interesting bugs. |
| **Why It Matters** | Many of the most interesting properties (P1, P5, P8, P9) require leader elections to have occurred. This reachability assertion helps Antithesis prioritize those paths. |

### P20. Snapshot taken during write load

| | |
|---|---|
| **Priority** | High |
| **Type** | Reachability |
| **Property** | A snapshot is triggered while writes are actively being applied. |
| **Invariant** | `Reachable("snapshot during active writes")` — Place inside `fsmSnapshot()` when the store has recent write activity. Reachable is correct because we want Antithesis to find and explore the snapshot-under-load path. SUT-side instrumentation required. |
| **Antithesis Angle** | Checkpoint of branching — once Antithesis reaches this state, it can branch and explore what happens next (deadlocks, stalls, corruption). |
| **Why It Matters** | The v9.4.3 deadlock (#2537) was specifically triggered by snapshot during writes. This reachability ensures Antithesis gets to that state. |

### P21. Follower receives snapshot stream

| | |
|---|---|
| **Priority** | Medium |
| **Type** | Reachability |
| **Property** | A follower receives and installs a full snapshot from the leader. |
| **Invariant** | `Reachable("follower installed snapshot from leader")` — Place in `fsmRestore()`. Reachable is correct because snapshot restore is a critical but rare path. SUT-side instrumentation required. |
| **Antithesis Angle** | Add a lagging node or restart a node that's far behind the leader's log. The snapshot streaming path was reworked in v10.0.0 (PR #2499) to prevent leader starvation. |
| **Why It Matters** | Snapshot streaming is how far-behind followers catch up. The v10.0.0 rework shows this path is complex and bug-prone. |

## Implementation Status

| Property | Status | Assertion Location | Test Command |
|----------|--------|-------------------|--------------|
| P1 | Implemented | `parallel_driver_write_read`, `eventually_data_integrity` | Workload |
| P2 | Implemented | `eventually_convergence` | Workload |
| P3 | Implemented | `parallel_driver_nondeterministic` | Workload |
| P4 | Implemented | `eventually_convergence` (FSM index match check) | Workload |
| P5 | Implemented | `parallel_driver_write_read` (linearizable read-back) | Workload |
| P6 | Implemented | `parallel_driver_strong_read` | Workload |
| P7 | Implemented | `parallel_driver_strong_read` (freshness bounds) | Workload |
| P8 | Implemented | `anytime_leader_safety` + SUT observer (`store/store.go`) | Workload + SUT |
| P9 | Implemented | `eventually_convergence` Sometimes("leader election completes after failure") | Workload |
| P10 | Implemented | `parallel_driver_follower_ops` (rejoin after crash) | Workload |
| P11 | Implemented | `eventually_data_integrity` (acked write verification) | Workload |
| P12 | Implemented | `parallel_driver_follower_ops` (queued writes) | Workload |
| P13 | Partially covered | P20 confirms snapshot path is reached; full liveness assertion requires SUT-side write tracking during snapshot | SUT |
| P14 | Implemented | `parallel_driver_follower_ops` (follower forwarding) | Workload |
| P15 | Implemented | `parallel_driver_write_read` (HTTP status checks) | Workload |
| P16 | Not implemented | Would require monitoring WAL file size from workload or SUT-side assertion | — |
| P17 | Not implemented | Would require SUT-side pool counter assertion | — |
| P18 | Implemented | `command/sql/processor.go` panic recovery `Reachable` | SUT |
| P19 | Implemented | `store/store.go` observer `Reachable("leader election observed")` | SUT |
| P20 | Implemented | `store/store.go` fsmSnapshot `Reachable("snapshot initiated")` | SUT |
| P21 | Implemented | `store/store.go` fsmRestore `Reachable("follower installed snapshot from leader")` | SUT |

## Assumptions

- Properties P8, P19, P20, P21 have SUT-side instrumentation (Go SDK assertions in rqlite source code)
- Workload drives writes to both leader and followers, uses all consistency levels
- 3-node cluster is the minimum for meaningful Raft testing
- Antithesis can kill/restart individual containers and inject network partitions

## Open Questions

- Should CDC delivery be a property? At-least-once delivery to webhooks could be verified, but requires a webhook receiver in the test topology.
- Should auto-backup (S3/GCS) be tested? Would require a MinIO container in the topology.
- Are there version compatibility concerns if testing a single version? P10 (version compatibility focus) seems less relevant for single-version testing.
- How aggressive should node restarts be? Too frequent may prevent the cluster from ever stabilizing.
