#!/usr/bin/env bash
# Drifted copy (format string changed from [WARN] to [WARNING])
# bashdup:copied-from ../lib/logging.sh#log_warn reason="single-file distribution"
log_warn() {
  local msg="$1"
  if [[ -n "$msg" ]]; then
    printf '[WARNING] %s\n' "$msg" >&2
  fi
}
