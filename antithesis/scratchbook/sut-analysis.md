# SUT Analysis: rqlite

## System Overview

rqlite is a distributed relational database that combines SQLite with Raft consensus into a single Go binary. It provides a REST API for SQL operations with tunable read consistency levels and automatic leader forwarding.

**Key design principle:** Single binary, no external dependencies. BoltDB is embedded for Raft log storage, SQLite is the data engine.

## Architecture

### Component Map

```
                    ┌─────────────────────────────────────┐
                    │           rqlited binary             │
                    │                                      │
  HTTP clients ───► │  ┌──────────┐    ┌───────────────┐  │
                    │  │ HTTP API │───►│    Proxy       │  │
                    │  │ (http/)  │    │ (leader fwd)   │  │
                    │  └──────────┘    └───────┬───────┘  │
                    │                          │          │
                    │  ┌───────────────────────▼───────┐  │
                    │  │         Store (store/)         │  │
                    │  │  ┌─────────┐  ┌────────────┐  │  │
                    │  │  │  Raft   │  │    FSM     │  │  │
                    │  │  │(hashicorp│  │(applies to │  │  │
                    │  │  │ /raft)  │  │  SQLite)   │  │  │
                    │  │  └────┬────┘  └─────┬──────┘  │  │
                    │  │       │              │         │  │
                    │  │  ┌────▼────┐  ┌─────▼──────┐  │  │
                    │  │  │ BoltDB  │  │  SQLite    │  │  │
                    │  │  │(raft log│  │  (db/)     │  │  │
                    │  │  │+stable) │  │  WAL mode  │  │  │
                    │  │  └─────────┘  └────────────┘  │  │
                    │  └───────────────────────────────┘  │
                    │                                      │
  Other nodes ◄───► │  ┌──────────────────────────────┐   │
   (TCP mux)       │  │  Cluster RPC (cluster/)       │   │
                    │  │  Header=1: Raft traffic       │   │
                    │  │  Header=2: Cluster forwarding  │   │
                    │  └──────────────────────────────┘   │
                    │                                      │
                    │  ┌────────┐  ┌──────────┐           │
                    │  │  CDC   │  │ Snapshot  │           │
                    │  │(cdc/) │  │(snapshot/)│           │
                    │  └────────┘  └──────────┘           │
                    └─────────────────────────────────────┘
```

### Request Paths

**Write path:** HTTP POST `/db/execute` → Parse JSON → Build protobuf `ExecuteRequest` → Proxy tries local Store → Store checks leadership → Marshal + compress → `raft.Apply()` → BoltDB log append → Replicate to quorum → FSM applies to SQLite → Return results with `raft_index`

**Read path (linearizable):** HTTP GET `/db/query?level=linearizable` → Store acquires `readerMu.RLock` → `VerifyLeader()` via quorum heartbeat → Wait for FSM to reach commit index → Query SQLite locally → Return results

**Read path (weak, default):** HTTP GET `/db/query` → Store checks local leadership state → Query SQLite directly → Return results (~1s staleness possible)

**Read path (none):** Direct SQLite read, optionally bounded by `freshness` parameter. Can be served by any node including non-voters.

**Read path (strong):** Query serialized through Raft log like a write — slowest but strictest.

**Follower forwarding:** Follower receives request → Store returns `ErrNotLeader` → Proxy finds leader address → Cluster client dials leader's TCP mux Header=2 → Sends serialized request → Returns response with `X-RQLITE-SERVED-BY` header

### Inter-Node Communication

Single TCP listener on RaftAddr with binary protocol mux:
- **Header=1 (Raft):** Consensus messages (AppendEntries, RequestVote, InstallSnapshot) via `tcp.Layer`
- **Header=2 (Cluster):** Application-level RPC (forwarded queries, joins, removals, backups) via length-prefixed protobuf

Cluster RPC types: Execute, Query, ExecuteQuery, Backup, Load, RemoveNode, Join, Stepdown, GetNodeMeta.

## State Management

### SQLite Configuration
- WAL mode with `SYNCHRONOUS=off` (Raft provides durability)
- `wal_autocheckpoint=0` (rqlite controls checkpoints manually)
- Two connection pools: RW (MaxOpenConns=1, enforces serial writes) and RO (multiple connections)
- Foreign keys configurable via `-fk` flag

### Raft State
- **BoltDB** stores Raft log and stable state at `raft.db`
- **FSM index tracking:** `fsmIdx` (atomic.Uint64) — latest log index applied
- **DB applied index:** `dbAppliedIdx` (atomic.Uint64) — latest index that mutated the database
- **Modification time:** `dbModifiedTime` (AtomicTime with RWMutex) — last database mutation timestamp

### Non-Deterministic Function Handling
Before a write enters the Raft log, `RANDOM()` and time functions (`datetime('now')`, `strftime()`, etc.) are rewritten with concrete values. This ensures all replicas produce identical results. Disable with `?norwrandom` or `?norwtime`.

### Queued Writes
HTTP service supports `?queue` parameter for batched writes. Uses an internal queue with:
- Monotonic sequence numbers (mutex-protected)
- Background goroutine that batches and flushes
- Configurable capacity, batch size, and timeout
- Returns immediately to client — durability window until batch commits through Raft

## Concurrency Model

### Key Synchronization Primitives
| Primitive | Location | Protects |
|---|---|---|
| `readerMu sync.RWMutex` | `store.go:367` | Blocks ALL reads during WAL checkpoint |
| `cdcMu sync.RWMutex` | `store.go:336` | CDC setup/teardown vs FSM apply |
| `dbMu sync.RWMutex` | `swappable_db.go` | Database pointer during swap/restore |
| `snapshotCAS` | `store.go` | Ensures single concurrent snapshot |
| `snapshotSync` | `store.go` | Coordinates snapshot with subscribers |
| `fsmIdx atomic.Uint64` | `store.go` | Wait-free FSM index tracking |
| `fsmTarget ReadyTarget` | `store.go` | Broadcast when FSM reaches target index |
| `leaderObserversMu` | `store.go:388` | Leader change notification subscribers |
| `seqMu sync.Mutex` | `queue.go` | Queue sequence number monotonicity |
| `poolMu sync.RWMutex` | `cluster/client.go` | Connection pool map |

### Critical Invariants
1. **Hashicorp Raft guarantees Apply and Snapshot are never concurrent** — the FSM relies on this
2. **Single SQLite write connection** — MaxOpenConns=1 on RW pool serializes writes
3. **SwappableDB.Swap holds exclusive lock** — readers see either old or new DB, never partial state
4. **snapshotCAS** — only one snapshot operation at a time (non-blocking check-and-set)

### Goroutine Lifecycle
Main spawns: TCP mux listener, cluster RPC handler, HTTP server, queue processor, Raft workers, CDC event processor, auto-backup, snapshot reaper, discovery polling, stat reporters, leader observation channel consumer.

## Snapshot Mechanism

### Triggers
- Log entry count exceeds `SnapshotThreshold` (default 8192)
- WAL size exceeds `SnapshotThresholdWALSize`
- Periodic `SnapshotInterval`
- Manual via `/snapshot` endpoint

### Process
1. `snapshotSync.Sync()` — waits for all subscribers to acknowledge
2. `snapshotCAS.Begin()` — acquires exclusive snapshot lock
3. Temporarily set `SYNCHRONOUS=FULL` on SQLite
4. Checkpoint WAL to main database file
5. Write snapshot data with CRC32 checksum
6. Raft truncates log up to snapshot index
7. Old snapshots reaped (keep N recent)

### Restore
1. Extract snapshot to temp file
2. Remove clean-snapshot marker
3. `SwappableDB.Swap()` — exclusive lock, close old DB, rename, open new
4. Update FSM indices atomically
5. Mark CDC for re-registration

## Failure-Prone Areas

### 1. Leader Election Transitions
- In-flight writes during leadership change: `raft.Apply()` can return `ErrLeadershipLost`
- Followers may have stale leader address after election
- Linearizable reads must handle term changes mid-verification

### 2. Snapshot/WAL Interplay
- Recent deadlock bug in WAL checkpoint truncation (v9.4.3, issue #2537)
- Snapshot reaping could starve leader when streaming to slow followers (fixed in v10.0.0)
- Crash between checkpoint completion and WAL validity marking leaves unclear state

### 3. CDC Enable/Disable Race
- TOCTOU between checking `cdcEnabled.Is()` and accessing `cdcStreamer` in `fsmApply`
- If CDC disabled between check and use, may reference stale channel

### 4. Error Masking in DB Layer
- Recent bug (v9.4.2, issue #2530): error conditions returned `nil` instead of actual error in query timeout and RETURNING clause paths

### 5. Queued Write Durability Window
- Queued writes return success before Raft commit
- If leader crashes during batch window, queued writes are lost
- No client-visible indication of uncommitted state

### 6. Observer Channel Overflow
- `observerChan` is buffered (50 entries); rapid Raft observations can overflow silently
- Leader change notifications dropped if subscriber channels are full

## Existing Test Strategy

### Unit Tests (128 test files)
- **store/**: 14 test files — Raft consensus, FSM, snapshots, WAL, multi-node scenarios
- **db/**: 13 test files — SQLite abstraction, WAL management, checkpoints, CDC hooks
- **http/**: 6 test files — API endpoints, authentication, consistency levels
- **cluster/**: 8 test files — Inter-node RPC, retries, failures
- **snapshot/**: 14 test files — Snapshot creation, incremental, WAL reaping

### E2E Tests (Python)
- `system_test/e2e/single_node.py`, `multi_node.py`, `auto_clustering.py`
- Require building binaries first, then running against real processes

### What Tests Do NOT Cover
1. **Disk failures** — No ENOSPC, write failure, or slow I/O tests
2. **Network partitions** — No asymmetric partition, split-brain, or high-latency tests
3. **Concurrent faults** — No tests combining leader election + in-flight writes + snapshot
4. **Graceful shutdown under load** — Hardcoded 10s timeout, no test for pending writes during shutdown
5. **Resource exhaustion** — No memory pressure, FD exhaustion, or connection pool starvation tests
6. **Clock skew** — No tests for time-dependent Raft behavior under clock anomalies

## Assumptions

- Hashicorp Raft library correctly implements Raft consensus (not tested by rqlite)
- BoltDB provides correct fsync semantics
- SQLite WAL mode is correct
- TCP connections are reliable within a data center (no Byzantine faults)
- System clocks are reasonably synchronized (Raft uses wall-clock timeouts)

## Open Questions

- What happens if BoltDB's fsync fails silently? Does rqlite detect and recover?
- Can a slow follower receiving a snapshot stream cause backpressure on the leader's write path?
- Is there a window during `fsmRestore` where a query could see partially-restored state?
- How does the system behave under sustained memory pressure (GC pauses affecting Raft heartbeats)?
