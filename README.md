# bashdup

English | [日本語](README_ja.md)

A duplicate code (clone) and origin-drift detection CLI dedicated to Bash and POSIX shell scripts.

## Features

- **Single static binary in Pure Go (`CGO_ENABLED=0`)** — zero external network calls and zero runtime dependencies.
- **AST-based analysis (`mvdan.cc/sh/v3/syntax`)** — ignores differences in comments, blank lines, indentation, and `function` keyword style, and never misinterprets `# ...` inside strings or heredocs as comments.
- **Two-layer detection + nested merge** — detects both function-level clones (`*syntax.FuncDecl`) and contiguous statement windows (including single compound `while`/`case` blocks), suppressing smaller inner matches in favor of the largest enclosing clone.
- **Two comparison modes**
  - `strict` (Type-1): exact structural, variable name, and literal comparison.
  - `normalized` (Type-2): alpha-renames user variable names and data literals while preserving command names, option flags, and shell special variables (`$1`, `$@`, `$#`, `$?`, etc.).
- **Shell-specific comment directives**
  - `# bashdup:ignore`, `# bashdup:ignore-start` / `# bashdup:ignore-end`, `# bashdup:ignore-file`
  - `# bashdup:copied-from <path>#<func_name>` — excludes intentionally vendored functions (such as helpers embedded in standalone distribution scripts) from clone errors while automatically verifying them for **Sync Drift** and **Broken References** against the original source.

## Installation

### Prebuilt Binaries / `mise`

Download an archive from [GitHub Releases](https://github.com/noissefnoc/bashdup/releases), or install via `mise`:

```bash
mise use -g github:noissefnoc/bashdup
```

### With Go

```bash
go install github.com/noissefnoc/bashdup/cmd/bashdup@latest
```

### Build from Source (`mise`)

```bash
mise install
mise run build
./bin/bashdup --version
```

## Usage

```bash
bashdup [flags] [paths...]
```

When paths are omitted, `bashdup` recursively scans `.` and automatically discovers shell scripts by extension (`.sh`, `.bash`; `.bats`/`.mksh`/`.ksh` when matching `--variant`) and shebang line.

### Flags

| Flag | Description | Default |
| :--- | :--- | :--- |
| `--mode` | Comparison mode (`strict`, `normalized`) | `strict` |
| `--variant` | Shell dialect (`bash`, `posix`, `mksh`, `bats`) | `bash` |
| `--min-stmts` | Minimum recursive statement count | `3` |
| `--min-nodes` | Minimum AST node count | `20` |
| `--min-lines` | Minimum line count | `5` |
| `--threshold` | Maximum allowed duplication percentage (`0` fails on any clone) | `0` |
| `--format` | Output format (`text`, `json`) | `text` |
| `--check-drift` | Validate `# bashdup:copied-from` references against their origins | `true` |
| `--require-reason` | Require `reason="..."` on ignore directives | `false` |
| `--exclude` | Exclude glob pattern (repeatable, supports `**`) | - |
| `--version`, `-v` | Print version and exit | - |

### Exit Codes

- `0`: Passed (no threshold violation, drift, broken reference, directive violation, or syntax error)
- `1`: Failed (duplication threshold exceeded, Sync Drift, Broken Reference, or directive diagnostic)
- `2`: Error (CLI usage error, file I/O error, or shell syntax error)

## Comment Directives

### Suppressing Clone Checks

```bash
# bashdup:ignore reason="standalone distribution script"
log_info() {
  printf '[INFO] %s\n' "$1" >&2
}

# bashdup:ignore-start reason="boilerplate header"
set -euo pipefail
IFS=$'\n\t'
# bashdup:ignore-end
```

To exclude an entire file, add `# bashdup:ignore-file reason="..."`.

### Origin Tracking & Drift Detection (`copied-from`)

```bash
# Relative to the file containing this directive
# bashdup:copied-from ../lib/logging.sh#log_info reason="single-file distribution"
log_info() {
  printf '[INFO] %s\n' "$1" >&2
}

# Leading '/' resolves relative to the Git repository root (or CWD if none)
# bashdup:copied-from /lib/logging.sh#log_warn reason="single-file distribution"
log_warn() {
  printf '[WARN] %s\n' "$1" >&2
}
```

## Development

```bash
mise run vet
mise run test
mise run build
mise run lint-goreleaser
```

## License

[MIT](LICENSE)
