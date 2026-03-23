# Deployment Topology: rqlite in Antithesis

## Overview

Minimal topology for testing rqlite's distributed consensus, replication, and fault tolerance. rqlite has no external dependencies (single binary with embedded BoltDB and SQLite), so the topology is straightforward.

```
                        ┌────────────────────┐
                        │   workload client   │
                        │  (Go test driver)   │
                        │  /opt/antithesis/   │
                        │   test/v1/rqlite/   │
                        └────────┬───────────┘
                                 │ HTTP API
                    ┌────────────┼────────────┐
                    │            │            │
                    ▼            ▼            ▼
           ┌──────────┐  ┌──────────┐  ┌──────────┐
           │ rqlite-1 │◄►│ rqlite-2 │◄►│ rqlite-3 │
           │ (node 1) │  │ (node 2) │  │ (node 3) │
           │ :4001 API│  │ :4001 API│  │ :4001 API│
           │ :4002 Raft│  │ :4002 Raft│  │ :4002 Raft│
           └──────────┘  └──────────┘  └──────────┘
                    ◄── Raft consensus ──►
```

## Containers

### 1. rqlite-1, rqlite-2, rqlite-3 (Service)

| | |
|---|---|
| **Role** | Service (SUT) |
| **Image source** | New Dockerfile based on existing `Dockerfile` in repo root |
| **What it runs** | `rqlited` — single rqlite server process |
| **Replica count** | 3 (minimum for Raft quorum — tolerates 1 failure) |
| **Ports** | 4001 (HTTP API), 4002 (Raft + Cluster RPC) |
| **Network connections** | Each node connects to the other two on port 4002 (Raft consensus + cluster forwarding). Workload client connects to all three on port 4001. |
| **Persistent state** | Raft log (BoltDB) + SQLite database in `/rqlite/file/data` |

**Startup configuration:**

```bash
# Node 1 (bootstrap node)
rqlited -node-id node1 \
  -http-addr 0.0.0.0:4001 \
  -raft-addr 0.0.0.0:4002 \
  -bootstrap-expect 3 \
  -join rqlite-1:4002,rqlite-2:4002,rqlite-3:4002 \
  /rqlite/file/data

# Nodes 2 and 3 (identical, different node-id)
rqlited -node-id node2 \
  -http-addr 0.0.0.0:4001 \
  -raft-addr 0.0.0.0:4002 \
  -bootstrap-expect 3 \
  -join rqlite-1:4002,rqlite-2:4002,rqlite-3:4002 \
  /rqlite/file/data
```

**Key flags for Antithesis testing:**
- `-raft-snap 1024` — Lower snapshot threshold to trigger snapshots more frequently
- `-raft-snap-wal-size 4194304` — 4MB WAL threshold for more frequent snapshots
- `-raft-election-timeout 2s` — Slightly longer to avoid excessive elections, but short enough to test failover
- `-raft-heartbeat-timeout 1s`
- `-fk` — Enable foreign key constraints for richer SQL testing

**Dockerfile approach:**

The repo has an existing multi-stage `Dockerfile`. For Antithesis, we need:
1. Build stage: compile `rqlited` with the Antithesis Go instrumentor for coverage instrumentation and assertion cataloging
2. Runtime stage: Alpine-based with the instrumented binary
3. Include the Antithesis Go SDK for SUT-side assertions

### 2. workload (Client)

| | |
|---|---|
| **Role** | Client (workload driver) |
| **Image source** | New Dockerfile — Go binary with Antithesis SDK |
| **What it runs** | Workload binary that exercises rqlite via HTTP API |
| **Replica count** | 1 |
| **Network connections** | Connects to rqlite-1:4001, rqlite-2:4001, rqlite-3:4001 |

**Behavior:**
1. On startup, emit `setup_complete` lifecycle event to signal readiness
2. Stay alive (sleep loop), letting Antithesis invoke test commands from the test template

**Test template location:** `/opt/antithesis/test/v1/rqlite/`

**Test commands (planned):**
- `parallel_driver_writes` — Continuous write workload (INSERT/UPDATE/DELETE with various patterns)
- `parallel_driver_reads` — Continuous read workload at all consistency levels
- `serial_driver_consistency_check` — Verify acknowledged writes are readable
- `eventually_cluster_healthy` — Verify cluster converges to healthy state
- `finally_data_integrity` — Final check that all acknowledged writes survived
- `anytime_status_check` — Poll `/status` and `/readyz` endpoints for health

**SDK requirements:**
- `github.com/antithesishq/antithesis-sdk-go` — Assert and lifecycle packages
- HTTP client for rqlite REST API (standard library `net/http`)

## Dependencies

**None.** rqlite is self-contained. No external databases, message brokers, or service meshes required. This is ideal for Antithesis — minimal state space.

## Network Configuration

All containers on a single Docker network. Antithesis controls network partitions and latency injection.

| Source | Destination | Protocol | Port | Purpose |
|---|---|---|---|---|
| workload | rqlite-{1,2,3} | HTTP | 4001 | SQL operations, status checks |
| rqlite-{1,2,3} | rqlite-{1,2,3} | TCP | 4002 | Raft consensus + cluster RPC |

## SDK Selection

| Component | Language | SDK Needed | Purpose |
|---|---|---|---|
| rqlited (SUT) | Go | `antithesis-sdk-go` | SUT-side assertions (P8, P18, P19, P20, P21), coverage instrumentation via Go instrumentor |
| workload (client) | Go | `antithesis-sdk-go` | Workload assertions (P1-P17), lifecycle events, random input generation |

## Instrumentation Plan

### SUT-Side (rqlited)

The Go instrumentor (`antithesis-go-instrumentor`) should be run on the rqlite source to:
1. **Assertion cataloging** — Register all `assert.Always`, `assert.Sometimes`, `assert.Reachable`, `assert.Unreachable` calls at startup
2. **Coverage instrumentation** — Enable Antithesis to track branch coverage for smarter exploration

Planned SUT-side assertion locations:
- `store/store.go` in Raft observer goroutine: `Reachable("leader election observed")` (P19)
- `store/store.go` in `fsmSnapshot()`: `Reachable("snapshot during active writes")` (P20)
- `store/store.go` in `fsmRestore()`: `Reachable("follower installed snapshot from leader")` (P21)
- `command/sql/processor.go` outside panic recovery: `Unreachable("SQL parser panic escaped recovery")` (P18)
- `store/store.go` in leader observation: `Always(leaders_in_term <= 1, ...)` (P8, requires tracking)

### Workload-Side

All property checks from P1-P17 that can be verified via the HTTP API.

## Docker Compose Structure (Planned)

```yaml
services:
  rqlite-1:
    image: rqlite-antithesis:latest
    container_name: rqlite-1
    command: [rqlited args for node1]
    networks: [antithesis-net]

  rqlite-2:
    image: rqlite-antithesis:latest
    container_name: rqlite-2
    command: [rqlited args for node2]
    networks: [antithesis-net]

  rqlite-3:
    image: rqlite-antithesis:latest
    container_name: rqlite-3
    command: [rqlited args for node3]
    networks: [antithesis-net]

  workload:
    image: rqlite-workload:latest
    container_name: workload
    depends_on: [rqlite-1, rqlite-2, rqlite-3]
    networks: [antithesis-net]

networks:
  antithesis-net:
    driver: bridge
```

## Assumptions

- 3 nodes is sufficient for meaningful Raft testing (quorum = 2, tolerates 1 failure)
- No read-only (non-voter) nodes needed in initial topology — can add later if read-scaling properties are desired
- No CDC webhook receiver needed in initial topology — CDC properties deferred
- No MinIO container needed — auto-backup properties deferred
- The existing Dockerfile can be adapted for Antithesis (multi-stage build with instrumentor added)

## Open Questions

- Should we include a 4th or 5th rqlite node to test 2-failure tolerance? This increases state space significantly.
- Should one node be configured as `-raft-non-voter` to test read-replica behavior?
- What snapshot threshold values give the best balance between frequent snapshots (for coverage) and system stability?
- Should the workload use the `rqlite` CLI client or direct HTTP calls? Direct HTTP gives more control.
