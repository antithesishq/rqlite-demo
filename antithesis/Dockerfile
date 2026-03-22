# Antithesis Dockerfile for rqlite
# Multi-stage: instrument → build → runtime (SUT) and workload

# =============================================================================
# Stage 1: Go instrumentor — transforms source for Antithesis coverage
# =============================================================================
FROM golang:1.25-bookworm AS instrumentor

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# Install the Antithesis Go instrumentor and run it.
# This produces: /instrumented/customer (instrumented source),
#                 /instrumented/symbols (symbol table .sym.tsv),
#                 /instrumented/notifier (runtime helper module)
RUN go get -tool github.com/antithesishq/antithesis-sdk-go/tools/antithesis-go-instrumentor@latest && \
    go mod tidy
RUN mkdir /instrumented && \
    go tool antithesis-go-instrumentor \
      -skip_test_files=true \
      -skip_protobuf_files=true \
      /src /instrumented

# =============================================================================
# Stage 2: Build rqlited from the instrumented source tree
# =============================================================================
FROM golang:1.25-bookworm AS builder

# Install C compiler for CGO (go-sqlite3 requires it)
RUN apt-get update && apt-get install -y --no-install-recommends \
    gcc libc6-dev && \
    rm -rf /var/lib/apt/lists/*

# Copy the instrumented source tree and notifier module
COPY --from=instrumentor /instrumented/customer /src
COPY --from=instrumentor /instrumented/notifier /notifier

WORKDIR /src
ENV CGO_ENABLED=1

# Build rqlited from the instrumented source
RUN go build -o /rqlited ./cmd/rqlited/.

# =============================================================================
# Stage 3: SUT runtime image — rqlite node
# =============================================================================
FROM debian:bookworm-slim AS rqlite

RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates curl && \
    rm -rf /var/lib/apt/lists/*

# Copy the instrumented rqlited binary
COPY --from=builder /rqlited /usr/local/bin/rqlited

# Copy symbol table for Antithesis symbolization
COPY --from=instrumentor /instrumented/symbols/ /symbols/

# Create data directory
RUN mkdir -p /rqlite/data

EXPOSE 4001 4002

ENTRYPOINT ["rqlited"]
CMD ["-node-id", "node0", "-http-addr", "0.0.0.0:4001", "-raft-addr", "0.0.0.0:4002", "/rqlite/data"]

# =============================================================================
# Stage 4: Workload image — test driver
# =============================================================================
FROM golang:1.25-bookworm AS workload-builder

WORKDIR /src
COPY antithesis/workload/go.mod antithesis/workload/go.sum ./
RUN go mod download
COPY antithesis/workload/ .

# Build the workload entrypoint
RUN CGO_ENABLED=0 go build -o /workload .

# Build all test commands
RUN CGO_ENABLED=0 go build -o /test-cmds/first_init ./cmd/first_init && \
    CGO_ENABLED=0 go build -o /test-cmds/parallel_driver_write ./cmd/parallel_driver_write && \
    CGO_ENABLED=0 go build -o /test-cmds/parallel_driver_read ./cmd/parallel_driver_read && \
    CGO_ENABLED=0 go build -o /test-cmds/parallel_driver_queued_write ./cmd/parallel_driver_queued_write && \
    CGO_ENABLED=0 go build -o /test-cmds/anytime_check_leader ./cmd/anytime_check_leader && \
    CGO_ENABLED=0 go build -o /test-cmds/anytime_check_convergence ./cmd/anytime_check_convergence && \
    CGO_ENABLED=0 go build -o /test-cmds/singleton_driver_backup ./cmd/singleton_driver_backup && \
    CGO_ENABLED=0 go build -o /test-cmds/eventually_check_writes ./cmd/eventually_check_writes && \
    CGO_ENABLED=0 go build -o /test-cmds/finally_validate ./cmd/finally_validate

FROM debian:bookworm-slim AS workload

RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates bash curl && \
    rm -rf /var/lib/apt/lists/*

COPY --from=workload-builder /workload /usr/local/bin/workload

# Copy setup-complete script as fallback
COPY antithesis/setup-complete.sh /usr/local/bin/setup-complete.sh
RUN chmod +x /usr/local/bin/setup-complete.sh

# Copy test commands into the test template directory
COPY --from=workload-builder /test-cmds/ /opt/antithesis/test/v1/rqlite/

ENTRYPOINT ["/usr/local/bin/workload"]
