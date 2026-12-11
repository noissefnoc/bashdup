#!/usr/bin/env bash
# bashdup:ignore reason="shared helper intentionally kept"
shared_helper() {
  local msg="$1"
  if [[ -n "$msg" ]]; then
    printf '[HELPER] %s\n' "$msg" >&2
  fi
  return 0
}

# bashdup:ignore-start reason="boilerplate header"
set -euo pipefail
IFS=$'\n\t'
# bashdup:ignore-end

emit_template() {
  cat <<'EOF'
# bashdup:ignore-file
# bashdup:unknown-directive-inside-heredoc
EOF
}
