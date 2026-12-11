#!/usr/bin/env bash
log_info() {
  local msg="$1"
  if [[ -n "$msg" ]]; then
    printf '[INFO] %s\n' "$msg" >&2
  fi
}

log_warn() {
  local msg="$1"
  if [[ -n "$msg" ]]; then
    printf '[WARN] %s\n' "$msg" >&2
  fi
}
