#!/usr/bin/env bash
set -euo pipefail

# Exact function clone candidate
deploy_service() {
  local target_env="$1"
  if [[ -z "$target_env" ]]; then
    printf '[ERR] target_env is required\n' >&2
    return 1
  fi
  mkdir -p "/var/tmp/${target_env}"
  printf '[INFO] deploying to %s\n' "$target_env"
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    -e|--env)
      ENV_NAME="$2"
      shift 2
      ;;
    -v|--verbose)
      VERBOSE=1
      shift
      ;;
    *)
      printf 'unknown flag: %s\n' "$1" >&2
      exit 1
      ;;
  esac
done
