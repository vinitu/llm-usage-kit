#!/bin/sh
# Runs the tests with the race detector and fails when the statement coverage of the module is
# below the floor (percent, default 100). Used by "make cover" and by CI.
set -eu
floor="${1:-100}"
profile="$(mktemp)"
trap 'rm -f "$profile"' EXIT
go test -race -coverprofile="$profile" ./...
total="$(go tool cover -func="$profile" | awk '/^total:/ { sub("%", "", $3); print $3 }')"
echo "coverage: ${total}% (floor ${floor}%)"
if ! awk -v t="$total" -v f="$floor" 'BEGIN { exit !(t + 0 >= f + 0) }'; then
  echo "not covered:"
  go tool cover -func="$profile" | awk '$3 != "100.0%" && $1 != "total:"'
  exit 1
fi
