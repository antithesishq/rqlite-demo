# SUT Analysis: rqlite

## Overview

rqlite is a lightweight, distributed relational database built on SQLite with Raft consensus. It ships as a single binary with no external dependencies. All writes go through Raft consensus; reads support multiple consistency levels. The system uses a forked go-sqlite3 driver with WAL mode and a custom snapshot store for efficient log truncation.

## Architecture

### Entry Point

**`cmd/rqlited/main.go`** — Single binary server. Initialization sequence:
1. Signal handling (SIGINT/SIGTERM)
2. TCP network mux on the Raft address (single port, multiplexed)
3. Raft transport layer via `tcp.Layer`
4. Store creation (Raft-backed SQLite)
5. Cluster service on `MuxClusterHeader` (byte 2)
6. Cluster client for leader forwarding
7. CDC service (optional, webhook-based change streaming)
8. HTTP REST API server
9. Store open (loads persisted Raft state + database)
10. Cluster bootstrap or join
11. Auto-backup service (optional, S3/GCS/local)

### Component Map

| Component | Package | Role | Key State |
|-----------|---------|------|-----------|
| REST API | `http/` | Client-facing HTTP endpoints | In-flight requests, write queue |
| Proxy | `proxy/` | Try-local-then-forward routing | Leader address cache |
| Store | `store/` | Raft consensus + FSM | Raft log, SQLite DB, snapshot metadata |
| Database | `db/` | SQLite abstraction (WAL mode) | RW connection (1), RO pool, WAL files |
| Cluster | `cluster/` | Inter-node protobuf-over-TCP RPC | Connection pools per peer |
| Snapshot | `snapshot/` | Full + incremental snapshot management | Snapshot files, WAL staging directory |
| CDC | `cdc/` | Change Data Capture to webhooks | FIFO queue, high watermark |
| Queue | `queue/` | Batched write queue | In-memory statement buffer |
| Command | `command/proto/` | Protobuf definitions | N/A |

### Communication Protocols

- **Client → Node**: HTTP REST (JSON request/response)
- **Node → Node (Raft)**: TCP mux header byte 1, Hashicorp Raft transport
- **Node → Node (Cluster)**: TCP mux header byte 2, protobuf with 8-byte length prefix
- **Node → Webhook (CDC)**: HTTP POST with JSON payload

### Request Paths

**Write path:**
```
HTTP POST /db/execute
  → QueryParams parsing (tx, timeout, queue, etc.)
  → SQL rewriting (RANDOM() → fixed seed, datetime('now') → fixed value)
  → If queued: Queue.Write() → return sequence# immediately
              → runQueue() goroutine batches and applies via Raft
  → If sync: Proxy.Execute()
      → Store.Execute() if leader
          → Marshal to proto.Command
          → raft.Apply() (replicates to followers)
          → FSM applies when committed → SQLite Execute
      → If ErrNotLeader: forward to leader via Cluster client
  → HTTP Response: JSON with results, raft index, served-by header
```

**Read path:**
```
HTTP GET /db/query?level=<consistency>
  → SQL rewriting
  → Proxy.Query()
      → NONE: direct local SQLite query (fastest, may be stale)
      → WEAK: verify local leadership, then query
      → LINEARIZABLE: waitForLinearizableRead() with quorum heartbeat
          (may upgrade to STRONG if needed)
      → STRONG: send through Raft log (total ordering, slowest)
      → If ErrNotLeader: forward to leader via Cluster client
  → HTTP Response: JSON with rows, raft index
```

## State Management

### Persistence Layers

1. **SQLite database** (`db.sqlite`) — Primary data store, WAL mode, `SYNCHRONOUS=off` (Raft provides durability)
2. **BoltDB** (`raft.db`) — Raft log storage via `go.etcd.io/bbolt`
3. **Snapshot store** (`wsnapshots/`) — Full snapshots (data.db) + incremental (data.wal), CRC32 checksums
4. **WAL staging** (`wal-staging/`) — Intermediate WAL files during snapshot creation
5. **CDC FIFO queue** — Persistent event queue surviving restarts

### Critical State Transitions

- **SwappableDB** (`db/swappable_db.go`): Allows hot-swapping the entire SQLite database during restore/load operations. Protected by `dbMu sync.RWMutex` — swap takes exclusive lock, all reads/writes take shared lock.
- **FSM Apply** (`store/store.go:2454`): Single-threaded by Raft guarantee. Updates `fsmIdx` (atomic), signals `fsmTarget` subscribers, applies to SQLite, updates `dbAppliedIdx` if database mutated.
- **Snapshot creation** (`store/store.go:2522`): Serialized by `snapshotCAS` (check-and-set lock). Sets `SYNCHRONOUS=FULL` during snapshot, restores to `OFF` after. Raft guarantees `fsmApply()` and `fsmSnapshot()` never run concurrently.

### In-Flight State at Risk During Failures

| State | Location | Durability | Lost on crash? |
|-------|----------|------------|----------------|
| Raft log entries | BoltDB | Durable | No |
| SQLite data | data.db + WAL | Durable (Raft provides) | No |
| Write queue buffer | In-memory channel | Ephemeral | **Yes** |
| CDC event buffer | Channel + FIFO | Partially durable | Events in channel lost |
| HTTP in-flight requests | Goroutine stack | Ephemeral | **Yes** |
| Leader address cache | In-memory | Ephemeral | Yes (re-discovered) |

## Concurrency Model

### Synchronization Primitives

**Custom atomics** (`internal/rsync/`):
- `AtomicBool`: int32 with atomic load/store — used for `open`, `cdcEnabled`, `cdcRegistered`
- `AtomicTime`: time.Time with RWMutex — used for `fsmUpdateTime`, `appendedAtTime`
- `AtomicMonotonicUint64`: monotonically increasing uint64
- `AtomicMap`: generic thread-safe map

**Key mutexes in Store** (`store/store.go`):
- `cdcMu sync.RWMutex` (line 336): Protects CDC streamer state
- `readerMu sync.RWMutex` (line 367): Blocks all reads during WAL checkpoint edge cases
- `leaderObserversMu sync.RWMutex` (line 388): Protects leader change observer list
- `notifyMu sync.Mutex` (line 406): Protects bootstrap/notification state
- `snapshotCAS` (line 356): Serializes concurrent snapshot attempts

**Key mutexes in DB** (`db/`):
- `dbMu sync.RWMutex` in SwappableDB: Protects database hot-swap
- `allOptimizedMu sync.Mutex`: Protects PRAGMA optimize state
- Single RW connection (`MaxOpenConns=1`), pooled RO connections

**Ready/Target pattern** (`internal/rsync/ready_target.go`):
- `Subscribe(target)` returns channel closed when value ≥ target
- Used for linearizable reads and applied-index waiting
- Multiple readers use RLock, writer uses Lock for Signal()

### Goroutine Architecture

- **FSM Apply**: Single-threaded by Raft — the critical serialization point
- **runQueue()**: Single goroutine processing batched writes from the queue
- **Leader observer**: Goroutine watching Raft LeaderObservation channel, notifies registered observers via non-blocking sends
- **CDC leaderLoop**: Reads from FIFO, delivers to webhook with retry
- **snapshotSync**: Coordinates pre-snapshot pauses via registered channels

### Lock Ordering (Inferred)

1. Snapshot path: `snapshotSync.chsMu` → `snapshotCAS.mu` → database operations (via `readerMu`)
2. CDC path: `cdcMu.Lock` (exclusive enable) vs `cdcMu.RLock` (shared apply)
3. SwappableDB: `dbMu.Lock` (exclusive swap) vs `dbMu.RLock` (shared read/write)

## Safety Guarantees (Claimed)

1. **Snapshot store is ground truth**: "If the Raft log is truncated up to index N, the snapshot store must be able to produce a complete database state at index N." — `snapshot/DESIGN.md:6-7`
2. **Incremental chain invariant**: "After the newest full snapshot, all subsequent snapshots must be incremental." — `snapshot/DESIGN.md:51-52`
3. **Crash-safe reaping**: Plan-execute pattern with idempotent operations, re-executed on startup if incomplete. — `snapshot/DESIGN.md:99-100`
4. **Non-blocking snapshot reads**: "Reading a snapshot must not block the leader from creating new snapshots." — `snapshot/DESIGN.md:21-23`
5. **CDC at-least-once delivery**: "Every committed change will be delivered to the webhook at minimum once." — `cdc/DESIGN.md:5`
6. **Linearizable reads**: System upgrades to STRONG reads when necessary to guarantee linearizability. — `store/store.go:1466-1468`
7. **Deterministic replication**: Non-deterministic functions (RANDOM(), datetime('now')) rewritten before Raft log storage. — `command/sql/processor.go:38-42`
8. **All writes through Raft**: Every mutation goes through `raft.Apply()` ensuring consensus before application.

## Liveness Guarantees (Claimed)

1. **Barrier completion**: "Blocks until all preceding operations have been applied to the database." — `store/store.go:993-997`
2. **Queued writes eventually processed**: `runQueue()` goroutine continuously drains the queue.
3. **CDC events eventually delivered**: Retry with configurable backoff (linear or exponential). — `cdc/DESIGN.md:113-129`
4. **WaitForCommitIndex**: Blocks until local Raft commit index ≥ given index, or timeout. — `store/store.go:1000-1007`
5. **Node recovery**: Recovering node eventually catches up via snapshot install + log replay.

## Bug Hotspots

### Critical: WAL Management
- **Files**: `db/checkpoint_manager.go`, `db/wal/*.go`, `db/db.go`
- **History**: 8+ distinct fixes in last 2 months — checkpoint deadlocks (#2537), missing fsync (#2458), error detection (#2530), synchronous mode handling (#2462)
- **Pattern**: WAL checkpoint/truncation under concurrent load is the most bug-prone area

### Critical: Snapshot Store
- **Files**: `snapshot/store.go`, `snapshot/sink.go`, `store/store.go`
- **History**: 30+ commits in last 3 months — blocking snapshot streams starving leader (#2471), reaping starvation (#2499), CRC32 validation gaps (#2488-2527), sink locking (#2550, #2556)
- **Pattern**: v10 major redesign of snapshot store; regression risk high

### Medium: Cluster Coordination
- **Files**: `cluster/*.go`, `cluster/disco/service.go`
- **History**: 5+ race condition fixes
- **Pattern**: Leadership state synchronization, discovery service timeout handling

### Medium: Database Error Handling
- **Files**: `db/db.go`, `store/fsm.go`
- **History**: Silent error ignoring (#2530), panic recovery (#2026), fatal-on-error patterns
- **Pattern**: Errors swallowed or converted to fatal crashes rather than graceful handling

## Existing Test Coverage

### Unit Tests (~128 test files)
- Store: single-node CRUD, transactions, consistency levels, parameter binding, foreign keys, backup/restore, snapshots, CDC
- DB: checkpoint modes, WAL management, pragmas, hooks, connection pooling
- HTTP/Cluster: endpoint behavior, inter-node communication, TLS

### E2E Tests (`system_test/e2e/`, 21 Python files)
- Single-node: CRUD, pragmas, unicode, raw JSON
- Multi-node: leader election, full cluster restart, node failure/recovery, leader redirect, membership management, queued writes, consistent reads
- Specialized: joining, auto-clustering, upgrades, CDC, extensions, auto-backup/restore

### Not Tested (Antithesis Opportunity)
- **Network partitions** (node unreachable but alive)
- **Partial failures** (slow disk, connection pool exhaustion, memory pressure)
- **Concurrent fault injection** (leader change during snapshot, checkpoint during write storm)
- **Timing-sensitive races** (leadership lost mid-apply, timeout at operation boundary)
- **Resource exhaustion** (WAL growth, file descriptors, connection pools)
- **Byzantine/corruption scenarios** (partial WAL corruption, truncated messages)

## External Dependencies

| Dependency | Version | Role | Failure Risk |
|-----------|---------|------|-------------|
| `hashicorp/raft` | v1.7.3 | Consensus | Leader election timeouts, log corruption |
| `rqlite/go-sqlite3` | v1.45.0 (fork) | SQLite driver + hooks | Checkpoint hangs, WAL truncation, corruption |
| `go.etcd.io/bbolt` | v1.4.3 | Raft log storage | Disk I/O stalls, slow reads |
| `aws/aws-sdk-go-v2` | various | S3 auto-backup | Upload timeouts, partial uploads |
| `rqlite/rqlite-disco-clients` | various | Cluster discovery | Stale registrations |

## Assumptions

- Raft's single-threaded FSM guarantee is the cornerstone of correctness — if `fsmApply()` and `fsmSnapshot()` ever ran concurrently, data corruption would result
- SQLite's WAL mode with `SYNCHRONOUS=off` is safe because Raft log + snapshots provide the durability guarantee
- The forked go-sqlite3 driver behaves identically to upstream except for added hooks (preupdate, commit, update)
- Non-deterministic function rewriting covers all sources of non-determinism in SQL execution

## Open Questions

- How does the system behave when BoltDB (Raft log storage) experiences I/O errors?
- What happens if a snapshot CRC32 check fails during restore — is there fallback?
- Can CDC FIFO queue grow unbounded if the webhook is permanently unreachable?
- What is the behavior when `snapshotCAS` lock is held indefinitely (e.g., stuck checkpoint)?
- Are there any code paths where SQLite operations bypass the SwappableDB's `dbMu` lock?
