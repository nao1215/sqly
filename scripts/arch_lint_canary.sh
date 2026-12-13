#!/bin/sh
# Plant one known dependency violation and fail unless go-arch-lint reports it.
#
# A passing `go-arch-lint check` cannot tell "no violations" from "no files
# checked"; an excludeFiles pattern once excluded every file in CI (see
# .go-arch-lint.yml). Run this from the repository root after the real check.
set -eu

# The work exclusion in .go-arch-lint.yml is a prefix match, so it would also
# hide any directory whose name starts with "work".
if shadowed=$(git ls-files | grep -E '^work[^/]+/' | cut -d/ -f1 | sort -u) && [ -n "$shadowed" ]; then
	echo "arch-lint canary: the work exclusion also hides these directories: $shadowed" >&2
	exit 1
fi

canary=domain/model/zz_arch_lint_canary.go
want="Component model shouldn't depend on github.com/nao1215/sqly/shell"

if [ -e "$canary" ]; then
	echo "arch-lint canary: $canary already exists; refusing to overwrite it" >&2
	exit 1
fi
trap 'rm -f "$canary"' EXIT

# model is a common leaf; importing the shell from it is never allowed.
cat >"$canary" <<'EOF'
package model

import _ "github.com/nao1215/sqly/shell"
EOF

if out=$(go-arch-lint check --output-color=false 2>&1); then
	echo "$out"
	echo "arch-lint canary: go-arch-lint passed with a planted violation; it is not checking the files under $(pwd)" >&2
	exit 1
fi

case "$out" in
*"$want"*)
	echo "arch-lint canary: go-arch-lint reported the planted violation"
	;;
*)
	echo "$out"
	echo "arch-lint canary: go-arch-lint failed, but not on the planted violation" >&2
	exit 1
	;;
esac
