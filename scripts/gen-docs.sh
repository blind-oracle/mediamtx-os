#!/usr/bin/env bash
# gen-docs.sh: regenerate the settings table in docs/configuration.md from the
# key registry in internal/bootcfg/schema.go (between the BEGIN/END markers).
set -euo pipefail
# shellcheck source=scripts/lib.sh
. "$(dirname "$0")/lib.sh"

doc="${REPO_ROOT}/docs/configuration.md"
tmp="$(mktemp -d)"
trap 'rm -rf "${tmp}"' EXIT
(cd "${REPO_ROOT}" && go run ./cmd/mediamtx-os gen-docs) >"${tmp}/table.md"
# The table is read from a file: awk -v would mangle backslashes, and BSD awk
# rejects newlines in -v values.
awk -v tablefile="${tmp}/table.md" '
	/<!-- BEGIN SETTINGS TABLE/ {
		print
		while ((getline line < tablefile) > 0) print line
		close(tablefile)
		skip = 1
		next
	}
	/<!-- END SETTINGS TABLE/ { skip = 0 }
	!skip { print }
' "${doc}" >"${tmp}/doc.md"
cat "${tmp}/doc.md" >"${doc}" # keep the file's mode
