#!/usr/bin/env bash
# check-stage.sh: static checks of the pi-gen stage and shell scripts.
#  - every *-run.sh and prerun.sh is executable (pi-gen silently skips others),
#    both on disk and in the git index
#  - the stage has prerun.sh and EXPORT_IMAGE
#  - text files use LF line endings
#  - shellcheck (if installed; SC2154 is off: pi-gen provides ROOTFS_DIR etc.)
set -euo pipefail
# shellcheck source=scripts/lib.sh
. "$(dirname "$0")/lib.sh"

cd "${REPO_ROOT}"
fail=0
stage="stage-mediamtx"

for f in "${stage}/prerun.sh" "${stage}/EXPORT_IMAGE"; do
	[ -f "${f}" ] || { echo "missing ${f}"; fail=1; }
done

while IFS= read -r f; do
	if [ ! -x "${f}" ]; then
		echo "not executable on disk: ${f}"
		fail=1
	fi
	if git ls-files --error-unmatch "${f}" >/dev/null 2>&1; then
		mode="$(git ls-files -s "${f}" | cut -d' ' -f1)"
		if [ "${mode}" != "100755" ]; then
			echo "not executable in git (run: git update-index --chmod=+x ${f}): ${f}"
			fail=1
		fi
	fi
done < <(find "${stage}" scripts -type f \( -name '*-run.sh' -o -name 'prerun.sh' -o \( -path 'scripts/*' -name '*.sh' ! -name 'lib.sh' \) \))

while IFS= read -r f; do
	if grep -q $'\r' "${f}"; then
		echo "CRLF line endings: ${f}"
		fail=1
	fi
done < <(find "${stage}" scripts .github -type f ! -name '*.tar.gz' ! -name 'mediamtx-os' 2>/dev/null)

if command -v shellcheck >/dev/null 2>&1; then
	find scripts "${stage}" -type f -name '*.sh' -print0 | xargs -0 shellcheck -x -S warning -e SC1091,SC2154 || fail=1
else
	echo "shellcheck not installed; skipping" >&2
fi

if [ "${fail}" -ne 0 ]; then
	die "stage checks failed"
fi
echo "stage checks passed"
