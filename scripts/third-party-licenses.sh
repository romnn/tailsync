#!/usr/bin/env bash
# Writes the license texts of all libraries in the release binaries to third-party-licenses.txt.
set -euo pipefail
cd "$(dirname "$0")/.."

# The platforms use different SQLite libraries, and `go list` needs no compiler for either.
modules() {
    local template='{{with .Module}}{{if not .Main}}{{.Path}} {{.Dir}}{{end}}{{end}}'
    GOOS=linux CGO_ENABLED=0 go list -tags=noassets -deps -f "$template" ./cmd/tailsync
    GOOS=darwin CGO_ENABLED=1 go list -tags=noassets -deps -f "$template" ./cmd/tailsync
    echo "Go $(go env GOROOT)"
}

modules | sort -u | while read -r name dir; do
    texts=$(find "$dir" -maxdepth 1 -type f \( -iname 'LICENSE*' -o -iname 'LICENCE*' -o -iname 'COPYING*' -o -iname 'NOTICE*' \) | sort)
    if [ -z "$texts" ]; then
        echo "$name has no license text in $dir" >&2
        exit 1
    fi
    printf '\n%s\n\n' "$name"
    while read -r text; do cat "$text"; done <<<"$texts"
done >third-party-licenses.txt
