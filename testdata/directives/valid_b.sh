#!/usr/bin/env bash
shared_helper() {
  local msg="$1"
  if [[ -n "$msg" ]]; then
    printf '[HELPER] %s\n' "$msg" >&2
  fi
  return 0
}

emit_template() {
  cat <<'EOF'
# bashdup:ignore-file
# bashdup:unknown-directive-inside-heredoc
EOF
}
