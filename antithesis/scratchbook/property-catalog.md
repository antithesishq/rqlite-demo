# Property Catalog: rqlite

## Category 1: Data Integrity Under Faults

Properties verifying that committed data is never lost or corrupted, even during node failures, leader elections, and snapshot operations.

### P01. Acknowledged writes survive leader failover

| | |
|---|---|
| **Priority** | High |
| **Type** | Safety |
| **Property** | A write that received an HTTP 200 response is always readable after any subsequent leader election completes. |
| **Invariant** | `Always`: After an execute request returns success with a Raft index, a subsequent linearizable read of the same data must return the written value. The workload tracks (write_index, expected_value) pairs and asserts after each leader change. Always is correct because a confirmed write must never be lost — any single violation is a bug. |
| **Antithesis Angle** | Fault injection kills the leader immediately after raft.Apply() returns but before the HTTP response reaches the client. Antithesis explores the timing window between Raft commit and HTTP acknowledgment, and between leader death and new leader election. |
| **Why It Matters** | Core durability guarantee. rqlite's reason for existing is durable distributed SQL. This is the #1 property users rely on. |

### P02. Replica convergence after partition heals

| | |
|---|---|
| **Priority** | High |
| **Type** | Liveness |
| **Property** | After a network partition heals, all nodes eventually return the same query results for the same data. |
| **Invariant** | `Sometimes(all_nodes_agree)`: After partition healing, the workload queries all nodes with `level=none` and checks that results converge. Sometimes is appropriate because convergence is a progress property — it must eventually happen but won't hold at every check during catch-up. |
| **Antithesis Angle** | Antithesis creates asymmetric partitions (node A can reach B but not C), then heals them. Explores whether follower log replay and snapshot install correctly restore full consistency. |
| **Why It Matters** | Partition tolerance is a fundamental distributed systems guarantee. Stale replicas that never converge would silently serve wrong data. |

### P03. Non-deterministic function rewriting ensures identical replicas

| | |
|---|---|
| **Priority** | High |
| **Type** | Safety |
| **Property** | After executing a statement containing RANDOM() or datetime('now'), all replicas produce identical results for that row. |
| **Invariant** | `Always`: The workload inserts rows with `RANDOM()` and `datetime('now')`, then queries all nodes (including followers with `level=none`) and asserts identical values. Always is correct because rewriting must work on every single statement — one miss means replica divergence. |
| **Antithesis Angle** | High-throughput writes with non-deterministic functions during leader elections. Explores whether rewriting happens before or after the Raft log boundary, and whether partially-applied batches maintain determinism. |
| **Why It Matters** | Replica divergence from non-deterministic functions is a known class of distributed database bugs. rqlite explicitly claims to handle this via SQL rewriting (command/sql/processor.go). |

### P04. Snapshot integrity — restored state matches pre-snapshot state

| | |
|---|---|
| **Priority** | High |
| **Type** | Safety |
| **Property** | A node restored from a snapshot returns identical query results to what was committed at the snapshot's Raft index. |
| **Invariant** | `Always`: After a snapshot-based restore (triggered by killing a node long enough to require snapshot install), the workload queries the restored node with `level=strong` and compares against known committed state. Always because snapshot corruption is catastrophic and must never happen. |
| **Antithesis Angle** | Kill a follower, write enough data to trigger snapshot + log truncation, restart the follower. Antithesis explores crash timing during snapshot creation (between checkpoint and CRC write) and during snapshot install (between file write and metadata update). |
| **Why It Matters** | Snapshot store is explicitly documented as "ground truth" (snapshot/DESIGN.md:6-7). The snapshot store has been a major bug hotspot with 30+ recent commits. |

### P05. Incremental snapshot chain invariant

| | |
|---|---|
| **Priority** | Medium |
| **Type** | Safety |
| **Property** | After the newest full snapshot, all subsequent snapshots are incremental. No full snapshot appears in the chain after an incremental one. |
| **Invariant** | `Always`: SUT-side assertion in snapshot store's `ValidateIncrementalChain` function. Always because the chain invariant is structural — any violation means the snapshot store is corrupted. **Needs SUT-side instrumentation** in `snapshot/store.go` at the chain validation point. |
| **Antithesis Angle** | Rapid snapshot creation under load, with node kills during snapshot persist. Explores whether crash during incremental snapshot creation can leave the chain in an invalid state. |
| **Why It Matters** | Explicitly claimed invariant in snapshot/DESIGN.md:51-52. Chain violation could cause data loss during restore. |

### P06. CRC32 checksums detect corruption

| | |
|---|---|
| **Priority** | Medium |
| **Type** | Reachability |
| **Property** | The snapshot CRC32 validation code path is exercised during restore operations. |
| **Invariant** | `Reachable`: SUT-side assertion at the CRC32 check point in snapshot restore. Reachable rather than Sometimes because we want to confirm the validation code runs, not assert a semantic condition. **Needs SUT-side instrumentation** in snapshot restore path. |
| **Antithesis Angle** | Force snapshot restores by killing followers for extended periods. Antithesis explores whether checksum validation actually runs during every restore path. |
| **Why It Matters** | CRC32 validation was a recent addition (PR #2488-2527), added in response to corruption bugs. Need to verify the check actually runs. |

## Category 2: Read Consistency

Properties verifying that reads at each consistency level behave as documented.

### P07. Linearizable reads see all prior acknowledged writes

| | |
|---|---|
| **Priority** | High |
| **Type** | Safety |
| **Property** | A linearizable read (`level=linearizable`) always returns data that includes all writes acknowledged before the read was issued. |
| **Invariant** | `Always`: The workload issues a write, waits for acknowledgment, then issues a linearizable read and asserts the write is visible. Always because linearizability is a per-operation guarantee — every read must be correct. |
| **Antithesis Angle** | Issue linearizable reads during leader elections. Antithesis explores the upgrade path from linearizable to strong reads (store/store.go:1466), and whether the quorum heartbeat check in `waitForLinearizableRead()` correctly prevents stale reads. |
| **Why It Matters** | Linearizable reads are rqlite's strongest read consistency guarantee. The system has explicit logic to upgrade to STRONG when needed (store/store.go:1466-1468). |

### P08. Strong reads are totally ordered with writes

| | |
|---|---|
| **Priority** | Medium |
| **Type** | Safety |
| **Property** | A strong read (`level=strong`) always reflects all writes that were applied to the Raft log before the read's log entry. |
| **Invariant** | `Always`: The workload maintains a monotonically increasing counter via writes, then issues strong reads and asserts the counter never goes backward. Always because strong reads go through Raft and must be totally ordered. |
| **Antithesis Angle** | Interleave strong reads with concurrent writes during leader transitions. Explores whether the Raft log correctly serializes reads and writes. |
| **Why It Matters** | Strong reads are used for testing and critical operations where total ordering is required. |

### P09. Stale reads bounded by freshness parameter

| | |
|---|---|
| **Priority** | Medium |
| **Type** | Safety |
| **Property** | A read with `level=none&freshness=Xs` returns an error or stale data no older than X seconds. |
| **Invariant** | `Always`: The workload writes a timestamped value, waits longer than the freshness window, then reads with `level=none&freshness=1s`. If the node's last FSM update is older than 1s, the read should return an error (not stale data). Always because the freshness bound must hold on every request. |
| **Antithesis Angle** | Partition a follower so it falls behind, then issue freshness-bounded reads. Explores whether the staleness detection correctly uses `fsmUpdateTime`. |
| **Why It Matters** | Freshness-bounded reads are the practical default for read scaling. If the bound is not enforced, applications silently get stale data. |

## Category 3: Distributed Coordination

Properties verifying Raft consensus, leader election, and cluster membership behavior.

### P10. At most one leader per term

| | |
|---|---|
| **Priority** | High |
| **Type** | Safety |
| **Property** | At any point in time, at most one node believes it is the leader for a given Raft term. |
| **Invariant** | `Always`: The workload periodically queries `/status` on all nodes and checks that no two nodes report `is_leader=true` for the same term. Always because split-brain is the most dangerous distributed systems failure. |
| **Antithesis Angle** | Network partitions that isolate the leader from some followers but not others. Antithesis explores whether Raft's term-based leadership correctly prevents split-brain during asymmetric partitions. |
| **Why It Matters** | Split-brain would allow conflicting writes on different nodes, violating the fundamental consensus guarantee. |

### P11. Leader election eventually completes

| | |
|---|---|
| **Priority** | High |
| **Type** | Liveness |
| **Property** | After the current leader dies, a new leader is elected within a bounded time (assuming a quorum of nodes is reachable). |
| **Invariant** | `Sometimes(new_leader_elected)`: After killing the leader, the workload polls `/status` on surviving nodes until one reports leadership. Sometimes because this is a progress property — it must eventually happen. |
| **Antithesis Angle** | Kill the leader at various points (mid-apply, mid-snapshot, mid-checkpoint). Antithesis explores whether in-flight operations on the dying leader interfere with election on surviving nodes. |
| **Why It Matters** | Cluster availability depends on timely leader election. Election failure means the cluster is completely unavailable for writes. |

### P12. Writes during leader election are not silently lost

| | |
|---|---|
| **Priority** | High |
| **Type** | Safety |
| **Property** | A write submitted during a leader election either succeeds (HTTP 200) or fails with an error — it is never silently dropped. |
| **Invariant** | `Always`: The workload continuously issues writes and tracks every response. For each write: if 200, verify data is readable later; if error, verify data is NOT present. Always because silent data loss is never acceptable. |
| **Antithesis Angle** | Flood writes during leader kill. Antithesis explores the window between raft.Apply() returning and the leader actually dying, and whether the proxy correctly returns errors for forwarded writes to a dead leader. |
| **Why It Matters** | The most common real-world failure mode. Users need to know whether their write succeeded or not to implement retry logic correctly. |

### P13. Node join eventually succeeds with available leader

| | |
|---|---|
| **Priority** | Medium |
| **Type** | Liveness |
| **Property** | A new node attempting to join the cluster eventually succeeds when a leader is available and reachable. |
| **Invariant** | `Sometimes(node_joined)`: Start a new rqlited process with `-join` pointing at the cluster. The workload checks `/nodes` until the new node appears. Sometimes because join is a progress property. |
| **Antithesis Angle** | Start a join while the leader is being killed or during a partition. Explores the infinite retry loop in cluster/client.go join logic and whether it correctly handles transient leader unavailability. |
| **Why It Matters** | Cluster scaling and recovery depend on nodes being able to join. The join path has an infinite retry loop (cluster/client.go:512-556) that could hang if the leader detection is broken. |

## Category 4: Queued Writes and Batching

Properties verifying the write queue's correctness guarantees.

### P14. Queued writes are eventually applied

| | |
|---|---|
| **Priority** | High |
| **Type** | Liveness |
| **Property** | A write submitted with `?queue` is eventually visible via a linearizable read, assuming the node stays alive. |
| **Invariant** | `Sometimes(queued_write_visible)`: The workload issues queued writes and periodically checks their visibility via linearizable reads. Sometimes because this is a progress property — the queue must eventually drain. |
| **Antithesis Angle** | Submit queued writes during leader elections. Explores whether the `runQueue()` goroutine correctly handles `ErrNotLeader` with its exponential backoff retry, and whether queued writes survive the retry. |
| **Why It Matters** | Queued writes are the primary high-throughput path ("orders of magnitude faster"). If the queue silently drops writes, users lose data without knowing it. |

### P15. Queued write ordering is preserved

| | |
|---|---|
| **Priority** | Medium |
| **Type** | Safety |
| **Property** | Queued writes submitted in sequence are applied in the same order (sequence numbers are monotonically increasing). |
| **Invariant** | `Always`: The workload submits numbered writes via the queue and reads them back, asserting the order matches. Always because ordering is a per-batch guarantee. |
| **Antithesis Angle** | High-throughput queued writes from multiple concurrent clients during leader transitions. Explores whether the `seqMu` mutex and `seqNum` atomic correctly maintain ordering across batches. |
| **Why It Matters** | Applications depend on write ordering for correctness (e.g., UPDATE after INSERT). Out-of-order application could cause constraint violations or data corruption. |

## Category 5: Snapshot and Recovery

Properties verifying snapshot creation, restore, and reaping under adversarial conditions.

### P16. Snapshot reaping does not delete active snapshots

| | |
|---|---|
| **Priority** | High |
| **Type** | Safety |
| **Property** | Snapshot reaping never deletes a snapshot that a follower is currently streaming. |
| **Invariant** | `Always`: SUT-side assertion in snapshot reaping path. The workload triggers frequent snapshots while a slow follower is catching up. Always because deleting an active snapshot would cause the follower to fail catastrophically. **Needs SUT-side instrumentation** in `snapshot/store.go` reaping logic. |
| **Antithesis Angle** | Slow follower streaming a snapshot while the leader creates new snapshots and triggers reaping. Antithesis explores the MRSW lock design that separates reads from reaping. This was explicitly a v10 redesign motivation (snapshot/DESIGN.md:21-23). |
| **Why It Matters** | Snapshot reaping starvation was a real bug (#2499). The v10 redesign specifically addressed blocking snapshot reads. |

### P17. Crash-safe reaping completes after restart

| | |
|---|---|
| **Priority** | Medium |
| **Type** | Liveness |
| **Property** | If a node crashes during snapshot reaping, the reaping operation completes on the next startup. |
| **Invariant** | `Sometimes(reaping_resumed)`: SUT-side assertion in `Store.check()` that detects and re-executes the REAP_PLAN file. Sometimes because crash during reaping is a rare event, but when it happens, recovery must occur. **Needs SUT-side instrumentation** in snapshot store startup path. |
| **Antithesis Angle** | Kill a node during snapshot reaping (between plan file write and operation completion). Antithesis explores whether the idempotent plan-execute pattern correctly handles all crash points. |
| **Why It Matters** | Explicitly claimed guarantee in snapshot/DESIGN.md:99-100. Crash-safety is the stated design goal of the plan-execute pattern. |

## Category 6: CDC (Change Data Capture)

Properties verifying CDC delivery guarantees.

### P18. CDC delivers all committed changes at least once

| | |
|---|---|
| **Priority** | Medium |
| **Type** | Safety |
| **Property** | Every write that is committed to the Raft log is eventually delivered to the CDC webhook at least once. |
| **Invariant** | `Always`: The workload tracks all acknowledged writes and the webhook receiver tracks all delivered CDC events. At the end of a test run (or periodically), assert that every committed write has a corresponding CDC event. Always because the at-least-once guarantee means no event is ever permanently lost. |
| **Antithesis Angle** | Leader failover during CDC delivery. Explores whether the FIFO queue and high watermark correctly handle leadership transitions without losing events. |
| **Why It Matters** | Explicitly claimed in cdc/DESIGN.md:5. CDC is used for real-time replication to downstream systems. Missed events cause downstream data loss. |

### P19. CDC high watermark is monotonically increasing

| | |
|---|---|
| **Priority** | Low |
| **Type** | Safety |
| **Property** | The CDC high watermark (last successfully delivered Raft index) never decreases during stable leadership. |
| **Invariant** | `Always`: SUT-side assertion on the high watermark update path. The watermark must only increase. Always because a decrease would cause duplicate delivery and potential re-processing of already-applied events. **Needs SUT-side instrumentation** in `cdc/service.go` watermark update. |
| **Antithesis Angle** | Concurrent CDC delivery and leadership transitions. Explores whether the watermark broadcast to cluster peers correctly handles the transition window. |
| **Why It Matters** | Monotonic watermark is the foundation of CDC's deduplication mechanism (cdc/DESIGN.md:43-44). |

## Category 7: Lifecycle and Error Handling

Properties verifying startup, shutdown, and error recovery.

### P20. Graceful shutdown drains in-flight requests

| | |
|---|---|
| **Priority** | Medium |
| **Type** | Liveness |
| **Property** | After receiving SIGTERM, the node completes in-flight requests before shutting down (within the shutdown timeout). |
| **Invariant** | `Sometimes(clean_shutdown)`: The workload issues writes, then signals SIGTERM, and checks that all writes that received HTTP 200 are durable. Sometimes because shutdown is a one-time event per node lifecycle. |
| **Antithesis Angle** | Send SIGTERM during active writes, snapshot creation, and CDC delivery. Explores the shutdown sequence (HTTP close → cluster close → optional remove → optional stepdown → Raft close → store close with snapshot). |
| **Why It Matters** | Graceful shutdown is critical for rolling upgrades. The shutdown timeout is fixed at 10 seconds (cmd/rqlited/main.go:58) with no timeout on individual close operations. |

### P21. Fatal CDC errors are observable

| | |
|---|---|
| **Priority** | Low |
| **Type** | Reachability |
| **Property** | The CDC `Fatalf` paths (store/store.go:2478, 2486, 2489) for streamer creation and hook registration failures are reachable. |
| **Invariant** | `Reachable`: SUT-side assertion at each `Fatalf` call site, converted to a non-fatal assertion for Antithesis. Reachable to confirm these error paths exist and can be triggered. **Needs SUT-side instrumentation** — replace `Fatalf` with assertion + graceful degradation. |
| **Antithesis Angle** | Fault injection during CDC hook registration in fsmApply. Explores whether the Fatalf calls are reachable and what happens if the node crashes at these points. |
| **Why It Matters** | These are crash-on-error paths with no graceful degradation. If reachable under fault injection, they represent availability risks. |

### P22. Database checkpoint never leaves inconsistent synchronous mode

| | |
|---|---|
| **Priority** | High |
| **Type** | Safety |
| **Property** | After a checkpoint operation (whether successful or failed), the SQLite synchronous mode is always restored to its original value. |
| **Invariant** | `Always`: SUT-side assertion after checkpoint completion verifying PRAGMA synchronous matches expected value. Always because leaving SYNCHRONOUS=FULL permanently would cause severe performance degradation, and leaving SYNCHRONOUS=OFF during snapshot would risk data loss. **Needs SUT-side instrumentation** in `db/db.go` checkpoint path. |
| **Antithesis Angle** | Kill node during checkpoint (between setting SYNCHRONOUS=FULL and the deferred restore to OFF). Explores whether the defer in db/db.go:768 always executes. This was a real bug (PR #2462). |
| **Why It Matters** | Synchronous mode handling during checkpoints was a real durability bug (#2458, #2462). The fix uses defer, but crash between set and defer registration could still be an issue. |

## Category 8: Concurrency and Timing

Properties targeting races and timing-sensitive behaviors where Antithesis is strongest.

### P23. Concurrent backup and snapshot do not corrupt state

| | |
|---|---|
| **Priority** | High |
| **Type** | Safety |
| **Property** | Issuing a `/db/backup` request concurrently with a Raft snapshot does not corrupt the database or produce an invalid backup. |
| **Invariant** | `Always`: The workload continuously triggers backups while writes and snapshots are in progress. Each backup is loaded into a separate SQLite instance and validated against known committed state. Always because corruption is never acceptable. |
| **Antithesis Angle** | Concurrent backup requests, snapshot creation, and WAL checkpoints. Explores the interaction between `readerMu` (blocks reads during checkpoint), `snapshotCAS` (serializes snapshots), and backup's read lock. |
| **Why It Matters** | Backups are the primary disaster recovery mechanism. Concurrent access to the SQLite database during snapshot/checkpoint is a known source of complexity. |

### P24. SwappableDB swap does not lose in-flight queries

| | |
|---|---|
| **Priority** | Medium |
| **Type** | Safety |
| **Property** | A database swap (during `/db/load` or snapshot restore) does not cause in-flight read queries to return errors or incorrect results. |
| **Invariant** | `Always`: The workload continuously queries while issuing load operations. Queries should either return pre-swap results, post-swap results, or a transient error — never corrupted/partial results. Always because data integrity must hold across swaps. |
| **Antithesis Angle** | Issue `/db/load` while concurrent reads are in progress. Explores whether `dbMu.RWMutex` correctly serializes the swap with in-flight operations and whether any code path bypasses the lock. |
| **Why It Matters** | SwappableDB is a custom concurrency primitive. The RWMutex must perfectly serialize swap vs. read/write — any bypass is a data corruption risk. |

### P25. Leadership observation reaches all registered observers

| | |
|---|---|
| **Priority** | Low |
| **Type** | Liveness |
| **Property** | When leadership changes, all registered leader observers eventually receive the notification. |
| **Invariant** | `Sometimes(all_observers_notified)`: SUT-side assertion that each registered observer channel receives the leadership change. Sometimes because it's a progress property — observers must eventually be notified. **Needs SUT-side instrumentation** in leader observer loop (store/store.go:2831). |
| **Antithesis Angle** | Rapid leader elections (kill leader repeatedly). Explores whether non-blocking sends to observer channels correctly handle slow consumers without dropping notifications permanently. |
| **Why It Matters** | CDC and discovery service rely on leader change notifications. If an observer misses a notification, it may operate on stale leadership state. |

## Implementation Status

| Property | Status | Location | Notes |
|----------|--------|----------|-------|
| P01 | Implemented | `parallel_driver_write`, `finally_validate` | Workload-side: write + linearizable read verification |
| P02 | Implemented | `anytime_check_convergence`, `finally_validate` | Workload-side: cross-node row count comparison |
| P03 | Implemented | `parallel_driver_write` | Workload-side: RANDOM()/datetime('now') cross-replica check |
| P04 | Implemented | `eventually_check_writes` | Workload-side: cross-node data consistency after snapshots |
| P05 | Implemented | `snapshot/snapshot.go:ValidateIncrementalChain()` | SUT-side: assert on chain validation |
| P06 | Implemented | `snapshot/restore.go:Restore()` | SUT-side: CRC32 validation during restore |
| P07 | Implemented | `parallel_driver_read` | Workload-side: linearizable read after acknowledged write |
| P08 | Implemented | `parallel_driver_read` | Workload-side: monotonic counter via strong reads |
| P09 | Implemented | `parallel_driver_read` | Workload-side: freshness-bounded reads on followers |
| P10 | Implemented | `anytime_check_leader` | Workload-side: split-brain detection via /status |
| P11 | Implemented | `anytime_check_leader` | Workload-side: leader existence check |
| P12 | Implemented | `parallel_driver_write`, `finally_validate` | Workload-side: no silent write loss |
| P13 | Not implemented | — | Needs dynamic node join/leave in workload |
| P14 | Implemented | `parallel_driver_queued_write` | Workload-side: queued write visibility |
| P15 | Implemented | `parallel_driver_queued_write` | Workload-side: queued write ordering |
| P16 | Not implemented | — | Needs SUT-side instrumentation in snapshot reaping |
| P17 | Not implemented | — | Needs SUT-side instrumentation in snapshot store startup |
| P18 | Not implemented | — | Needs CDC webhook receiver in workload |
| P19 | Not implemented | — | Needs SUT-side instrumentation in CDC watermark |
| P20 | Not implemented | — | Needs SIGTERM orchestration in workload |
| P21 | Not implemented | — | Needs SUT-side Fatalf conversion |
| P22 | Implemented | `db/db.go:CheckpointWithTimeout()`, `CheckpointTruncateWithTimeout()` | SUT-side: synchronous mode restore check |
| P23 | Implemented | `singleton_driver_backup` | Workload-side: backup validity during writes |
| P24 | Not implemented | — | Needs /db/load integration in workload |
| P25 | Not implemented | — | Needs SUT-side instrumentation in leader observer |

**Summary:** 17 of 25 properties implemented (68%). All high-priority properties except P16 are covered.

## Assumptions

- The workload can issue requests to all nodes in the cluster (not just the leader)
- SUT-side instrumentation properties (P16, P17, P19, P21, P25) still require additional assertions in the rqlite source code
- Workload-side properties are implemented in test commands under `antithesis/workload/cmd/`

## Open Questions

- Should we add properties for the auto-backup/restore path (S3/GCS)? This adds external dependency complexity.
- Are there additional properties worth testing around SQLite extension loading under faults?
- Should the workload test transaction rollback behavior (TX mode) under leader failover?
- How should we handle the `Fatalf` paths (P21) — convert to non-fatal for Antithesis or leave as crash assertions?
- P16 (snapshot reaping safety) is high priority but needs deeper SUT instrumentation in the MRSW lock design.
