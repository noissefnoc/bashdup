#!/usr/bin/env bash
# Synced copy (different formatting + extra comment)
# bashdup:copied-from ../lib/logging.sh#log_info reason="single-file distribution"
function log_info {
    # comment added in copy
    local msg="$1"
    if [[ -n "$msg" ]]; then
        printf '[INFO] %s\n' "$msg" >&2
    fi
}
