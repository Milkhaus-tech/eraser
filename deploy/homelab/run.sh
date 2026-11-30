#!/usr/bin/env bash
# Monthly people-search run, from a machine on a home connection. People-search sites turn
# away cloud servers such as GitHub's, which is why this step does not run there.
#
#   1. scan     search each site for your listing and record what it shows
#   2. monitor  read confirmation mail from people-search sites (inbox only)
#   3. confirm  click those confirmation links
#   4. digest   email you what still needs you, if anything
#
# Uses its own history (~/.eraser/history.db on this machine); the GitHub run keeps the
# email history. Nothing here sends a removal form: that is `eraser people-search remove`.
set -uo pipefail
cd "$(dirname "$0")/../.."
ERASER=${ERASER:-./eraser}
export ERASER_RUN_STARTED=$(date -u +%Y-%m-%dT%H:%M:%SZ)

"$ERASER" people-search scan || echo "scan finished with errors"
"$ERASER" monitor --once --days 10 --people-search-only || echo "monitor skipped"
"$ERASER" confirm --pending || echo "confirm skipped"
"$ERASER" digest
