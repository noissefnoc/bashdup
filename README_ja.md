# bashdup

[English](README.md) | 日本語

Bash / POSIX シェルスクリプト専用の重複コード（クローン）検知および「原本」ドリフト検証 CLI ツール。

## 特徴

- **Pure Go (`CGO_ENABLED=0`) の単一静的バイナリ** — 外部通信なし・ランタイム依存なし
- **AST ベース解析 (`mvdan.cc/sh/v3/syntax`)** — コメント・空行・インデント差・`function` キーワードの有無を吸収し、文字列やヒアドキュメント内の `# ...` をコメントとして誤認しない
- **2 層検出 + 入れ子マージ** — 関数単位 (`*syntax.FuncDecl`) と連続文ウィンドウ（単一の `while`/`case` 複合文を含む）を検出し、最大の重複ブロックのみを報告
- **2 つの比較モード**
  - `strict` (Type-1): 構造・変数名・リテラルの厳格比較
  - `normalized` (Type-2): ユーザー変数名とデータリテラルを α 変換しつつ、コマンド名・オプションフラグ・シェル特殊変数 (`$1`, `$@`, `$#`, `$?` 等) は保持
- **シェル特化コメントディレクティブ**
  - `# bashdup:ignore`, `# bashdup:ignore-start` / `# bashdup:ignore-end`, `# bashdup:ignore-file`
  - `# bashdup:copied-from <path>#<func_name>` — 単体配布スクリプト等で敢えて同梱した関数を重複エラーから除外しつつ、原本との乖離（Sync Drift）と参照切れ（Broken Reference）を自動検証

## インストール

### Prebuilt Binaries / `mise`

[GitHub Releases](https://github.com/noissefnoc/bashdup/releases) からバイナリをダウンロードするか、`mise` でインストールできます：

```bash
mise use -g github:noissefnoc/bashdup
```

### Go

```bash
go install github.com/noissefnoc/bashdup/cmd/bashdup@latest
```

### ローカルビルド (`mise`)

```bash
mise install
mise run build
./bin/bashdup --version
```

## 使い方

```bash
bashdup [flags] [paths...]
```

パス省略時はカレントディレクトリ (`.`) を走査します（拡張子 `.sh` / `.bash` および shebang による自動判定）。

### 主なフラグ

| フラグ | 説明 | 既定値 |
| :--- | :--- | :--- |
| `--mode` | 比較モード (`strict`, `normalized`) | `strict` |
| `--variant` | シェル方言 (`bash`, `posix`, `mksh`, `bats`) | `bash` |
| `--min-stmts` | 検出する最小再帰文数 | `3` |
| `--min-nodes` | 検出する最小 AST ノード数 | `20` |
| `--min-lines` | 検出する最小行数 | `5` |
| `--threshold` | 許容する重複率 (%)。`0` は 1 件でも検出で終了コード `1` | `0` |
| `--format` | 出力形式 (`text`, `json`) | `text` |
| `--check-drift` | `# bashdup:copied-from` の原本照合を有効化 | `true` |
| `--require-reason` | `ignore` 系ディレクティブに `reason="..."` を必須化 | `false` |
| `--exclude` | 除外 glob パターン（複数回指定可、`**` 対応） | - |
| `--version`, `-v` | バージョン表示 | - |

### 終了コード

- `0`: 重複（閾値超過）・ドリフト・参照切れ・ディレクティブ違反・構文エラーなし
- `1`: 重複検出（閾値超過）、Sync Drift、Broken Reference、ディレクティブ違反あり
- `2`: 引数エラー、ファイル読み込みエラー、対象スクリプトの構文エラー

## コメントディレクティブ

### 重複チェックの抑制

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

ファイル全体を除外する場合は `# bashdup:ignore-file reason="..."` を記述します。

### 原本参照とドリフト検知 (`copied-from`)

```bash
# 記載ファイルからの相対パス
# bashdup:copied-from ../lib/logging.sh#log_info reason="single-file distribution"
log_info() {
  printf '[INFO] %s\n' "$1" >&2
}

# 先頭 "/" 付きで Git リポジトリルート（無ければ CWD）基準
# bashdup:copied-from /lib/logging.sh#log_warn reason="single-file distribution"
log_warn() {
  printf '[WARN] %s\n' "$1" >&2
}
```

## 開発

```bash
mise run vet
mise run test
mise run build
mise run lint-goreleaser
```

## ライセンス

[MIT](LICENSE)
