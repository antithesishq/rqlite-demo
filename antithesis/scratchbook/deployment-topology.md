# Deployment Topology: rqlite

## Overview

rqlite is a self-contained single-binary system with no external dependencies (no separate database, message broker, or service mesh). The minimal Antithesis topology is a 3-node Raft cluster plus a workload driver. CDC testing adds a webhook receiver.

## Topology Diagram

```
                    +------------------------+
                    |   workload             |
                    |   (test driver +       |
                    |    CDC webhook recv)   |
                    +-----------+------------+
                                |
               HTTP REST (writes, reads, status)
                                |
          +---------------------+---------------------+
          |                     |                     |
+---------v----------+ +-------v-----------+ +-------v-----------+
|   rqlite-node-0    | |   rqlite-node-1   | |   rqlite-node-2   |
|   (initial leader)  | |   (follower)      | |   (follower)      |
+---------+----------+ +-------+-----------+ +-------+-----------+
          |                     |                     |
          +---------------------+---------------------+
                    Raft consensus (TCP mux)
                    Cluster RPC (TCP mux)
```

## Containers

### rqlite-node-0

| | |
|---|---|
| **Role** | Service (SUT) |
| **Image** | Custom Dockerfile — build rqlited from source |
| **What it runs** | `rqlited` with `-node-id node0 -http-addr 0.0.0.0:4001 -raft-addr 0.0.0.0:4002 -bootstrap-expect 3` |
| **Network** | Exposes HTTP (4001) and Raft (4002). Connects to node-1 and node-2 on Raft port. |
| **Replica count** | 1 |
| **Notes** | First node in bootstrap. Uses `-bootstrap-expect 3` for automatic cluster formation. |

### rqlite-node-1

| | |
|---|---|
| **Role** | Service (SUT) |
| **Image** | Same as rqlite-node-0 |
| **What it runs** | `rqlited` with `-node-id node1 -http-addr 0.0.0.0:4001 -raft-addr 0.0.0.0:4002 -join rqlite-node-0:4002 -bootstrap-expect 3` |
| **Network** | Exposes HTTP (4001) and Raft (4002). Connects to node-0 and node-2 on Raft port. |
| **Replica count** | 1 |

### rqlite-node-2

| | |
|---|---|
| **Role** | Service (SUT) |
| **Image** | Same as rqlite-node-0 |
| **What it runs** | `rqlited` with `-node-id node2 -http-addr 0.0.0.0:4001 -raft-addr 0.0.0.0:4002 -join rqlite-node-0:4002 -bootstrap-expect 3` |
| **Network** | Exposes HTTP (4001) and Raft (4002). Connects to node-0 and node-1 on Raft port. |
| **Replica count** | 1 |

### workload

| | |
|---|---|
| **Role** | Client (test driver) |
| **Image** | Custom Dockerfile — Go binary with Antithesis Go SDK |
| **What it runs** | 1. Emits `setup_complete` to signal readiness. 2. Sleeps / stays alive for Antithesis test commands. |
| **Network** | Connects to all three rqlite nodes on HTTP port (4001). Listens on a port for CDC webhook delivery. |
| **Replica count** | 1 |
| **Test template** | `/opt/antithesis/test/v1/rqlite/` containing test commands |

## No External Dependencies

rqlite embeds SQLite and uses BoltDB for Raft log storage — both are in-process. There are no external databases, caches, or message brokers to deploy. This keeps the topology minimal and the state space focused on rqlite's own behavior.

Auto-backup to S3/GCS is out of scope for initial testing. It can be added later with a MinIO container if needed.

## Dockerfile Plan

### SUT Image (rqlite nodes)

```dockerfile
# Build stage
FROM golang:1.24 AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=1 go install -tags "" ./cmd/rqlited

# Runtime stage
FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y ca-certificates && rm -rf /var/lib/apt/lists/*
COPY --from=builder /go/bin/rqlited /usr/local/bin/rqlited
ENTRYPOINT ["rqlited"]
```

**Notes:**
- `CGO_ENABLED=1` is required because go-sqlite3 uses cgo
- The Antithesis Go SDK instrumentation library should be linked if SUT-side assertions are added (properties P05, P06, P16, P17, P19, P21, P22, P25)
- Consider using Antithesis's instrumented base image for deeper coverage

### Workload Image

```dockerfile
# Build stage
FROM golang:1.24 AS builder
WORKDIR /src
COPY . .
RUN go build -o /workload ./antithesis/workload/

# Runtime stage
FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y ca-certificates && rm -rf /var/lib/apt/lists/*
COPY --from=builder /workload /usr/local/bin/workload
COPY antithesis/test-template/ /opt/antithesis/test/v1/rqlite/
ENTRYPOINT ["/usr/local/bin/workload"]
```

**Notes:**
- The workload binary emits `setup_complete` on startup and then stays alive
- Test commands in `/opt/antithesis/test/v1/rqlite/` drive the actual test logic
- Helper files in the test template use `helper_` prefix

## Docker Compose Structure

```yaml
services:
  rqlite-node-0:
    build:
      context: .
      dockerfile: antithesis/Dockerfile.rqlite
    command: >
      -node-id node0
      -http-addr 0.0.0.0:4001
      -raft-addr 0.0.0.0:4002
      -bootstrap-expect 3
      /rqlite/node0/data
    networks:
      - antithesis-net

  rqlite-node-1:
    build:
      context: .
      dockerfile: antithesis/Dockerfile.rqlite
    command: >
      -node-id node1
      -http-addr 0.0.0.0:4001
      -raft-addr 0.0.0.0:4002
      -join rqlite-node-0:4002
      -bootstrap-expect 3
      /rqlite/node1/data
    networks:
      - antithesis-net

  rqlite-node-2:
    build:
      context: .
      dockerfile: antithesis/Dockerfile.rqlite
    command: >
      -node-id node2
      -http-addr 0.0.0.0:4001
      -raft-addr 0.0.0.0:4002
      -join rqlite-node-0:4002
      -bootstrap-expect 3
      /rqlite/node2/data
    networks:
      - antithesis-net

  workload:
    build:
      context: .
      dockerfile: antithesis/Dockerfile.workload
    networks:
      - antithesis-net
    depends_on:
      - rqlite-node-0
      - rqlite-node-1
      - rqlite-node-2

networks:
  antithesis-net:
    driver: bridge
```

## SDK Selection

| Component | Language | SDK Needed |
|-----------|----------|-----------|
| Workload (test driver) | Go | **Antithesis Go SDK** — for assertions, `setup_complete` lifecycle signal |
| SUT (rqlite nodes) | Go | **Antithesis Go SDK** — for SUT-side assertions (P05, P06, P16, P17, P19, P21, P22, P25) |

Both the workload and SUT use Go, so a single SDK covers everything.

## rqlite Configuration for Testing

Recommended rqlited flags for Antithesis testing:

| Flag | Value | Rationale |
|------|-------|-----------|
| `-raft-snap` | `100` | Low threshold to trigger frequent snapshots (default is higher) |
| `-raft-snap-wal-size` | `1048576` (1MB) | Low WAL size threshold to exercise incremental snapshots |
| `-raft-election-timeout` | `1000ms` | Default; fast enough for Antithesis timescales |
| `-raft-heartbeat-timeout` | `1000ms` | Default; fast enough for Antithesis timescales |

Optional CDC flags (if testing CDC properties):

| Flag | Value | Rationale |
|------|-------|-----------|
| `-cdc-endpoint` | `http://workload:8080/cdc` | Point CDC webhook at workload receiver |
| `-cdc-batch-size` | `10` | Small batches for faster delivery |
| `-cdc-batch-timeout` | `100ms` | Low timeout to exercise batching |

## Assumptions

- 3 nodes is the minimum for meaningful Raft consensus testing (quorum = 2, tolerates 1 failure)
- All nodes run the same binary version (no mixed-version testing initially)
- No TLS for initial testing (simplifies topology; can be added later)
- No authentication for initial testing (simplifies workload; can be added later)
- CDC webhook receiver is co-located in the workload container (no separate container needed)

## Open Questions

- Should we add a 4th or 5th node to test larger quorums and non-voter replicas?
- Should we add a MinIO container for auto-backup testing?
- Should nodes use persistent volumes or ephemeral storage? (Ephemeral is simpler but prevents testing restart-from-disk scenarios)
- What snapshot/WAL thresholds give the best Antithesis coverage vs. performance tradeoff?
