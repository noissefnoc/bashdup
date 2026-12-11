#!/usr/bin/env bash
download_orders() {
  local endpoint="$1"
  local dest_path="$2"
  if [[ -z "$endpoint" ]]; then
    printf '[ERR] missing endpoint\n' >&2
    return 1
  fi
  curl -fsSL "$endpoint" -o "$dest_path"
  printf '[INFO] wrote orders to %s\n' "$dest_path"
}

prepare_workdir() {
  local work_dir="$1"
  if [[ -d "$work_dir" ]]; then
    mkdir -p "$work_dir"
    printf '[INFO] prepared workdir %s\n' "$work_dir"
  fi
}
