#!/usr/bin/env bash
set -euo pipefail

msg_file="${1:?commit message file path is required}"
msg="$(cat "$msg_file")"
subject="$(head -n 1 "$msg_file")"

# Allow git-generated merge and revert commits.
if [[ "$subject" =~ ^Merge\  || "$subject" =~ ^Revert\ \" ]]; then
  exit 0
fi

# 1. Enforce Conventional Commits format: <type>[(<scope>)][!]: <description>
conventional_re='^(feat|fix|docs|style|refactor|perf|test|build|ci|chore|revert)(\([a-zA-Z0-9._/-]+\))?!?: .+'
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
if ! printf '%s\n' "$msg" | grep -qiE '^Signed-off-by: .+ <.+@.+>$'; then
  cat >&2 <<EOF
ERROR: Commit message is missing a DCO Signed-off-by trailer.

Re-run with the -s flag:
  git commit -s -m "$subject"
EOF
  exit 1
fi
