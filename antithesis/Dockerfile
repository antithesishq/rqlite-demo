# Antithesis Dockerfile for rqlite
# Multi-stage build: instrument, build rqlited, build workload binaries, assemble images

# =============================================================================
# Stage 1: Instrument rqlite source with antithesis-go-instrumentor
# =============================================================================
FROM golang:1.25-bookworm AS instrumentor

RUN apt-get update && apt-get install -y --no-install-recommends \
    gcc \
    libc6-dev \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /src
COPY . /src

# Add the Antithesis SDK and instrumentor tool to the module
RUN go get github.com/antithesishq/antithesis-sdk-go@v0.7.0 && \
    go get -tool github.com/antithesishq/antithesis-sdk-go/tools/antithesis-go-instrumentor@v0.7.0 && \
    go mod tidy

# Run the instrumentor on the full source tree for coverage + assertion cataloging
RUN mkdir -p /instrumented && \
    go tool antithesis-go-instrumentor /src /instrumented

# =============================================================================
# Stage 2: Build rqlited from the instrumented source tree
# =============================================================================
FROM golang:1.25-bookworm AS builder

RUN apt-get update && apt-get install -y --no-install-recommends \
    gcc \
    libc6-dev \
    && rm -rf /var/lib/apt/lists/*

# Copy the instrumented source and notifier from the instrumentor stage.
# The instrumented go.mod has a replace directive pointing to ../notifier,
# so notifier must sit one level above the build directory.
COPY --from=instrumentor /instrumented/customer /instrumented/customer
COPY --from=instrumentor /instrumented/notifier /instrumented/notifier
COPY --from=instrumentor /instrumented/symbols /symbols

WORKDIR /instrumented/customer
ENV CGO_ENABLED=1

# Build rqlited from the instrumented source
RUN go mod download && go build -o /rqlited ./cmd/rqlited/.

# =============================================================================
# Stage 3: Runtime image for rqlited (SUT)
# =============================================================================
FROM debian:bookworm-slim AS rqlite

RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    && rm -rf /var/lib/apt/lists/*

# Create non-root user
RUN groupadd -g 1000 rqlite && \
    useradd -u 1000 -g rqlite -m rqlite

# Copy the instrumented binary
COPY --from=builder /rqlited /bin/rqlited

# Copy symbols for Antithesis triage
COPY --from=builder /symbols/ /symbols/

# Create data directory
RUN mkdir -p /rqlite/file/data && \
    chown -R rqlite:rqlite /rqlite/file

EXPOSE 4001 4002

USER rqlite

ENTRYPOINT ["rqlited"]

# =============================================================================
# Stage 4: Build workload test command binaries from Go
# =============================================================================
FROM golang:1.25-bookworm AS workload-builder

WORKDIR /workload
COPY antithesis/workload/ /workload/

RUN go mod tidy && go mod download

# Build all test command binaries. Each cmd/<name>/main.go becomes /out/<name>.
RUN mkdir -p /out && \
    for cmd_dir in /workload/cmd/*/; do \
        name=$(basename "$cmd_dir"); \
        CGO_ENABLED=0 go build -o "/out/${name}" "./cmd/${name}/"; \
    done

# =============================================================================
# Stage 5: Workload driver image
# =============================================================================
FROM debian:bookworm-slim AS workload

RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    bash \
    curl \
    && rm -rf /var/lib/apt/lists/*

# Copy compiled test command binaries into the test template directory
COPY --from=workload-builder /out/ /opt/antithesis/test/v1/rqlite/

# Ensure all test commands are executable
RUN chmod +x /opt/antithesis/test/v1/rqlite/*

# Copy setup-complete script
COPY antithesis/setup-complete.sh /opt/antithesis/setup-complete.sh
RUN chmod +x /opt/antithesis/setup-complete.sh

# Workload entrypoint: wait for cluster readiness, emit setup_complete, then sleep
COPY antithesis/workload-entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh

ENTRYPOINT ["/entrypoint.sh"]
