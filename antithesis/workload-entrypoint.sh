#!/usr/bin/env bash
set -euo pipefail

# Wait for the rqlite cluster to be ready before signaling setup_complete.
# We poll the leader node's readyz endpoint until it returns 200.

NODES="rqlite-1:4001 rqlite-2:4001 rqlite-3:4001"
MAX_WAIT=120
INTERVAL=2

echo "Waiting for rqlite cluster to become ready..."

elapsed=0
while [ "$elapsed" -lt "$MAX_WAIT" ]; do
  for node in $NODES; do
    if curl -sf "http://${node}/readyz" >/dev/null 2>&1; then
      echo "Cluster is ready (node ${node} responded to /readyz)"

      # Emit setup_complete to Antithesis
      /opt/antithesis/setup-complete.sh

      echo "setup_complete emitted, sleeping forever..."
      exec sleep infinity
    fi
  done
  sleep "$INTERVAL"
  elapsed=$((elapsed + INTERVAL))
done

echo "ERROR: Cluster did not become ready within ${MAX_WAIT}s"
exit 1
