#!/usr/bin/env bash
download_users() {
  local api_url="$1"
  local out_file="$2"
  if [[ -z "$api_url" ]]; then
    printf '[ERR] missing api_url\n' >&2
    return 1
  fi
  curl -fsSL "$api_url" -o "$out_file"
  printf '[INFO] wrote users to %s\n' "$out_file"
}

cleanup_cache() {
  local cache_dir="$1"
  if [[ -d "$cache_dir" ]]; then
    rm -rf "$cache_dir"
    printf '[INFO] removed cache %s\n' "$cache_dir"
  fi
}
