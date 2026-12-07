#!/usr/bin/env bash
# gen-docs.sh: regenerate the settings table in docs/configuration.md from the
# key registry in internal/bootcfg/schema.go (between the BEGIN/END markers).
set -euo pipefail
# shellcheck source=scripts/lib.sh
. "$(dirname "$0")/lib.sh"

doc="${REPO_ROOT}/docs/configuration.md"
table="$(cd "${REPO_ROOT}" && go run ./cmd/mediamtx-os gen-docs)"
tmp="$(mktemp)"
awk -v table="${table}" '
	/<!-- BEGIN SETTINGS TABLE/ { print; print table; skip = 1; next }
	/<!-- END SETTINGS TABLE/ { skip = 0 }
	!skip { print }
' "${doc}" >"${tmp}"
mv "${tmp}" "${doc}"
