#!/bin/bash
set -eu
here=$(cd -- "$(dirname -- "$0")" && pwd)
bash "$here/deploy.sh" --restart "$@"
journalctl -u dutyon.service -n 25 --no-pager
