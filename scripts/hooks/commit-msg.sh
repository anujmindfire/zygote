#!/usr/bin/env bash
set -euo pipefail

msg_file="${1:?commit message file path is required}"
msg="$(cat "$msg_file")"
subject="$(head -n 1 "$msg_file")"

# Existing signed-off requirements remain the default. CI may explicitly grandfather
# exact pre-policy commits without weakening validation for new contributions.
allow_legacy_dco=false
case "${2:-}" in
  "") ;;
  --allow-legacy-dco) allow_legacy_dco=true ;;
  *) echo "Unknown commit-msg validation option: $2" >&2; exit 2 ;;
esac

# Allow git-generated merge and revert commits.
if [[ "$subject" =~ ^Merge\  || "$subject" =~ ^Revert\ \" ]]; then
  exit 0
fi

# 1. Enforce Conventional Commits format: <type>[(<scope>)][!]: <description>
conventional_re='^(feat|fix|docs|style|refactor|perf|test|build|ci|chore|revert)(\([a-zA-Z0-9._/-]+(,[a-zA-Z0-9._/-]+)*\))?!?: .+'
if ! [[ "$subject" =~ $conventional_re ]]; then
  cat >&2 <<EOF
ERROR: Commit message does not follow Conventional Commits:
  $subject

Expected format:
  <type>(<optional-scope>): <short description>

Allowed types:
  feat, fix, docs, style, refactor, perf, test, build, ci, chore, revert

Example:
  git commit -s -m "refactor(cli): move commands into testable functions"
EOF
  exit 1
fi

# 2. Enforce DCO Signed-off-by trailer (matches .github/workflows/dco.yml).
if [[ "$allow_legacy_dco" != true ]] && ! printf '%s\n' "$msg" | grep -qiE '^Signed-off-by: .+ <.+@.+>
  cat >&2 <<EOF
ERROR: Commit message is missing a DCO Signed-off-by trailer.

Re-run with the -s flag:
  git commit -s -m "$subject"
EOF
  exit 1
fi
; then
  cat >&2 <<EOF
ERROR: Commit message is missing a DCO Signed-off-by trailer.

Re-run with the -s flag:
  git commit -s -m "$subject"
EOF
  exit 1
fi
