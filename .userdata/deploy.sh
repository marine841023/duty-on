#!/bin/bash
# Run on the device; no shared /tmp files and no service restart unless requested.
set -eu
here=$(cd -- "$(dirname -- "$0")" && pwd)
exec python3 "$here/deploy_runtime.py" "$@"
