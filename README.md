# ctx-slim

**Build the smallest useful context package for your AI coding assistant — offline.**

ctx-slim analyzes a local project, takes a description of your current problem, and produces a compact, structured Markdown package containing only the code and information that matter for that problem. By default it is copied straight to your clipboard, ready to paste into any AI conversation.

> ctx-slim does **not** use AI. It uses local code analysis and deterministic relevance ranking. Nothing is uploaded, no code is executed, no network is used, no telemetry exists.

```powershell
ctx-slim pack --task "The login endpoint returns HTTP 500 when a user submits valid credentials."
```

```text
ctx-slim v0.1.0

Repository analyzed successfully.

Files scanned:            64
Files selected:            4
Symbols extracted:        50
Estimated tokens:     ~3,000
Budget:                3,000
Estimator: heuristic-v1 (approximate; model-specific tokenization may differ)

[OK] Context package copied to clipboard.
```

## Contents

1. [The problem](#the-problem) · 2. [Features](#main-features) · 3. [Installation](#installation) · 4. [Usage](#usage-examples) · 5. [Command reference](#command-reference) · 6. [Extraction modes](#extraction-modes) · 7. [Token estimation](#token-estimation) · 8. [Budget](#budget-management) · 9. [Language support](#language-support) · 10. [Ignore rules](#ignore-rules) · 11. [Secrets](#secret-detection-and-redaction) · 12. [Clipboard](#clipboard-troubleshooting) · 13. [How ranking works](#how-relevance-ranking-works) · 14. [Architecture](#architecture) · 15. [Development](#development-and-testing) · 16. [Limitations](#current-limitations) · 17. [Roadmap](#roadmap)

## The problem

Developers waste context and message limits pasting entire files, giant logs, generated code and unrelated configuration into AI chats. The real question is:

> What is the smallest useful collection of information from my project that an assistant needs to understand my current problem?

ctx-slim answers it: you describe the problem (plain language, an error message, a stack trace, a compiler error — anything), and it selects relevant files and declarations, explains *why* each was chosen, and fits everything into a token budget you control.

## Main features

- **Offline and private** — no API key, no account, no network. Source code is parsed, never executed. Build scripts of scanned projects are never run.
- **Real Go analysis** — functions, methods and receivers, structs and fields, interfaces, aliases, constants/variables, imports, test functions and HTTP routes, via `go/parser`.
- **Task understanding** — extracts `file:line` diagnostics (Go, TypeScript, Python, stack traces; Windows and Unix paths), identifiers and keywords; every path is verified against the scanned repository.
- **Transparent ranking** — deterministic scoring; every selected file carries human-readable reasons. Uncertainty is shown (`Selection confidence`).
- **Dependency awareness** — resolves local Go imports from `go.mod`, follows used declarations with a bounded depth, and finds related tests.
- **Budgeted packing** — complete declarations only; low-priority items are dropped (and reported) rather than cutting high-priority ones.
- **Secret protection** — sensitive files are never read; secret-looking values are redacted from code, task text and output.
- **Safe filesystem access** — never leaves the repository root, never follows symlinks, bounded memory and file sizes.
- **Deterministic output** — same repository + same task + same flags = byte-identical package.

## Installation

Requirements: Go 1.22 or newer to build. No runtime dependencies (standard library only). Supported systems: Windows (amd64), Linux (amd64, arm64), macOS (amd64, arm64).

```bash
# from a clone
git clone https://github.com/raul-alberto/ctx-slim.git
cd ctx-slim
go build -trimpath -o ctx-slim ./cmd/ctx-slim          # Linux / macOS
```

```powershell
go build -trimpath -o ctx-slim.exe .\cmd\ctx-slim       # Windows PowerShell
```

```bash
# or install into $GOPATH/bin
go install github.com/raul-alberto/ctx-slim/cmd/ctx-slim@latest

# embed a version
go build -ldflags "-X github.com/raul-alberto/ctx-slim/internal/cli.Version=1.0.0" -o ctx-slim ./cmd/ctx-slim

# cross-compile
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o dist/ctx-slim.exe ./cmd/ctx-slim
GOOS=linux   GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o dist/ctx-slim-linux-arm64 ./cmd/ctx-slim
GOOS=darwin  GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o dist/ctx-slim-darwin-arm64 ./cmd/ctx-slim
```

## Usage examples

```powershell
# describe the problem in words
ctx-slim pack --task "The application crashes when saving a user."

# paste a compiler error or stack trace
ctx-slim pack --task "internal/auth/login.go:84:12: undefined: UserSession" --context-lines 12

# task from a file, or from a pipe
ctx-slim pack --task-file error.log
Get-Content error.log | ctx-slim pack --task-file -         # PowerShell
cat error.log | ctx-slim pack --task-file -                 # Unix

# preview what would be selected, copying nothing
ctx-slim plan --task "Fix the API authentication issue" --budget 6000

# no clipboard: print or save
ctx-slim pack --task "Fix authentication" --stdout
ctx-slim pack --task "Fix authentication" --out context.md

# smaller / larger packages
ctx-slim pack --task "..." --mode skeleton --budget 3000
ctx-slim pack --task "..." --mode full --budget 20000

# exclude noise, re-include something excluded by default
ctx-slim pack --task "Fix authentication" --exclude "internal/legacy/**"
ctx-slim pack --task "Why does this vendored lib panic" --include "vendor/lib/**"

# machine-readable output
ctx-slim pack --task "..." --format json --stdout

# start a project ignore file
ctx-slim init
```

Tip: the more concrete the task, the better the selection. File paths, `file:line` diagnostics, function names (`Handler.Login`, `saveUser()`) and quoted error messages are the strongest signals.

## Command reference

| Command | Purpose |
|---|---|
| `pack` | Analyze, build the package, copy it to the clipboard (or `--stdout` / `--out`). |
| `plan` | Show the ranking, reasons, symbols, estimated size and exclusions without copying or writing anything. |
| `init` | Create an example `.ctx-slimignore`. Refuses to overwrite unless `--force`. |
| `version` | Print the version. |
| `help [command]` | Show help. |

Flags for `pack` and `plan` (flags accept `-flag` and `--flag`):

| Flag | Default | Meaning |
|---|---|---|
| `--root DIR` | `.` | Project root. Nothing outside it is read. |
| `--task TEXT` | | The problem description (text, error, stack trace). |
| `--task-file FILE` | | Read the task from a file; `-` reads stdin (max 1 MiB). Not combinable with `--task`. |
| `--budget N` | `8000` | Token budget for the **entire** package (minimum 300). Estimated, see below. |
| `--mode` | `balanced` | `skeleton`, `balanced` or `full`. |
| `--context-lines N` | `10` | Lines of context around reported error locations (0–200). |
| `--depth N` | `1` | Dependency expansion depth for related declarations (0–5, 0 disables). |
| `--top-files N` | `8` | Maximum number of selected files (1–50). |
| `--include PATTERN` | | Re-include paths excluded by default or by `.ctx-slimignore` (repeatable). Never overrides secret protection. |
| `--exclude PATTERN` | | Exclude paths (repeatable). |
| `--format` | `markdown` | `markdown` or `json`. |
| `--verbose` | off | Extra diagnostics (never secrets). |
| `--max-file-size BYTES` | `524288` | Skip larger files. |
| `--max-files N` | `20000` | Stop scanning after N files (reported). |
| `--max-depth N` | `40` | Maximum directory depth. |
| `--max-scan-bytes N` | `268435456` | Total bytes read while scanning. |

`pack` only:

| Flag | Meaning |
|---|---|
| `--stdout` | Print the package to stdout (summary goes to stderr). Skips the clipboard. |
| `--out FILE` | Write the package to a file. Skips the clipboard. |
| `--no-clipboard` | Do not copy; requires `--stdout` or `--out` (otherwise the package would be discarded). |

Exit codes: `0` success · `1` runtime error · `2` usage error · `3` package produced but clipboard failed (the package is saved to a temporary file whose path is printed) · `130` interrupted (Ctrl+C).

Invalid or unknown flags are rejected, never silently ignored.

## Extraction modes

| Mode | Contains |
|---|---|
| `skeleton` | Overview, routes, function/method signatures, struct/interface/type declarations, constants and variables, imports, test names. **No function bodies.** For text-only files: matching lines. |
| `balanced` (default) | Skeleton **plus** complete bodies of directly relevant functions, the complete function around each reported error line (error line marked `>`), small related functions and tests, line-numbered excerpts for non-Go files. |
| `full` | Complete contents of the selected text files (redacted), subject to the budget. When a file does not fit, its skeleton is used instead. |

Partial output is always labelled (`Lines 70–98 of 212 (excerpt around line 84)`) and keeps the original line numbers. A declaration is either shown completely or as a signature with its `// L40-88` range — never silently cut.

## Token estimation

A token is not a word, and every model tokenizes differently. ctx-slim therefore **never claims an exact token count**.

- Estimator `heuristic-v1`: deterministic, offline, Unicode aware. Roughly one token per 4 bytes of letters, one per 3 digits, one per punctuation character, one per newline and per indentation run, one per CJK character. It tends to run slightly high for source code. Expect errors of tens of percent against any specific model tokenizer, in either direction.
- Exact numbers reported alongside: UTF-8 bytes, characters, words, lines (`--verbose`).
- The estimator sits behind the `tokenizer.Estimator` interface so offline model-specific tokenizers can be added later without touching the rest of the code.

Output always says "approximately" and names the estimator.

## Budget management

`--budget` is **your** target for the complete rendered package, including headings, metadata, decisions and notes. ctx-slim does not know or assume any provider's limits. The algorithm:

1. Build candidate sections, each with several variants (rich → lean), e.g. *full function body → signature*.
2. Rank sections by priority: error locations > exact-symbol bodies > relevant types > routes > related declarations > related tests > other signatures.
3. Pass 1 reserves the **leanest** variant of each section by priority, so every important declaration is represented before anything is enriched. Pass 2 upgrades sections to richer variants while budget remains.
4. The content budget is searched so the *final rendered output* (measured, including metadata) stays within the budget.
5. Anything that did not fit is summarised under **Excluded Information**.

If the task alone exceeds the budget, or even a minimal package cannot fit, ctx-slim fails with a clear message instead of producing a broken package.

## Language support

| Language | Analysis |
|---|---|
| **Go** | Structural (AST): packages, imports, functions, methods + receivers (incl. generics), structs + fields, interfaces, aliases, defined types, const/var groups, test functions, doc comments, identifier and qualified references, local import graph via `go.mod`, HTTP routes. Syntax errors do not abort analysis; recoverable declarations are used and a warning is shown. |
| Python, JavaScript, TypeScript, Rust, Java, C/C++, C#, Ruby, PHP, Shell, SQL, YAML, TOML, JSON, Markdown, … | **Generic text analysis only**: path/name/identifier/keyword relevance, matching lines and line-numbered excerpts. Clearly labelled *text-based; no structural analysis* in the output. No signatures, no relationships. |

The analyzer interface (`internal/language.Analyzer`) is language-agnostic; adding Python, TypeScript etc. means adding a package that implements it.

### HTTP route detection (Go)

Detected conservatively from call expressions whose first argument is a string literal path starting with `/`: `http.Handle` / `http.HandleFunc` (and Go 1.22 `"METHOD /path"` patterns), `ServeMux`-style `HandleFunc` on a variable, chi/gin/echo/fiber verb methods (`Get`, `GET`, …), and gorilla/mux `.Methods(...)`. The file must import `net/http` or a known router. Without type information only direct `http.Handle*` calls are certain; everything else is marked **heuristic**. Router group prefixes are not resolved; the literal path is reported as written. Non-literal paths are not reported.

## Ignore rules

Excluded by default: `.git .hg .svn node_modules vendor dist build target coverage .next .nuxt .venv venv __pycache__ .idea .cache .vscode .gradle .tox .mypy_cache .pytest_cache`, binary/media/archive/executable files (by extension and by content), generated files (`*.pb.go`, `*.min.js`, lock files, `Code generated … DO NOT EDIT`), data/log files, symlinks, files over the size limit, and sensitive files (see below).

A project-level `.ctx-slimignore` (root only) uses a documented subset of `.gitignore` syntax:

- `#` comments, blank lines (`\#` for a literal `#`)
- `*`, `?`, `[abc]`, `[!abc]`, `[a-z]`
- `**` as a whole segment: `**/x`, `a/**/b`, `a/**`
- trailing `/` = directories only; leading or inner `/` = anchored to the root; otherwise matches at any depth
- `!pattern` re-includes (last matching rule wins; a file cannot be re-included if its parent directory is excluded, as in Git)

Not supported: nested ignore files, `.gitignore` itself (it is not read), Git's rarer edge cases. Invalid patterns are reported as warnings and skipped. `--exclude` uses the same syntax. `--include` re-includes paths excluded by the default list or `.ctx-slimignore`, but never overrides secret, binary or size protections.

## Secret detection and redaction

A tool that copies code into chats must not leak credentials, so security takes priority over completeness. There is deliberately **no** `--allow-secrets` option.

1. **Sensitive files are never read:** `.env`, `.env.*` (but not `.env.example` / `.sample` / `.template` / `.dist`), `id_rsa`/`id_ed25519`/…, `credentials*`, `secrets*` (data extensions only — `secrets.go` is fine), `*.pem`, `*.key`, `*.p12`, `*.pfx`, `*.jks`, `.netrc`, `.npmrc`, `*.tfvars`, Terraform state, and similar. They are only counted under *Security Notes*.
2. **Content redaction** before analysis, ranking and output: private key blocks, AWS access keys, GitHub / GitLab / Slack / Stripe / npm / SendGrid / Google API tokens, JWTs, `sk-…` keys, Authorization headers, credentials in URLs, and secret-looking values assigned to names such as `password`, `secret`, `token`, `api_key` (quoted values in any file, bare values in `.env`/YAML/TOML/INI files). Obvious placeholders, messages and `${ENV}` references are left alone to avoid destroying code.
3. Replaced by `[REDACTED: POTENTIAL SECRET]`; line numbers are preserved. The package contains a **Security Notes** warning (file, rule names, line numbers — never values) and the terminal/log output never contains a value.
4. The task text is redacted too.

**Secret detection is best-effort and cannot guarantee that every sensitive value is found.** There is no entropy analysis. Review the package before sharing it. Absolute local paths found in the task are rewritten to repository-relative paths when they resolve to a scanned file; other text you type is yours to check.

## Clipboard troubleshooting

ctx-slim launches a fixed utility (never through a shell, no user data in command lines):

| System | Utility |
|---|---|
| Windows | `clip.exe` (UTF-16, so Unicode survives) |
| WSL | `clip.exe` first, then Linux tools |
| macOS | `pbcopy` |
| Linux Wayland | `wl-copy` (needs `WAYLAND_DISPLAY`) |
| Linux X11 | `xclip -selection clipboard`, else `xsel --clipboard --input` (needs `DISPLAY`) |

On failure ctx-slim exits with code 3, explains the problem, saves the package to a temporary file (path shown) and suggests `--stdout` / `--out`. On a headless Linux server there is no clipboard: use `--out context.md` or `--stdout`. Install `wl-clipboard` (Wayland) or `xclip` (X11) if the utility is missing. Over SSH, use `--stdout` and copy locally.

## How relevance ranking works

All scoring is integer arithmetic over local data. Highlights (see `internal/ranking`):

| Signal | Points |
|---|---|
| File path named in the task (ambiguous name) | 100 (60) |
| Diagnostic `file:line` | +40, and the enclosing symbol becomes the focus |
| Declared symbol equals an identifier in the task (exact / case-insensitive) | 50 / 35 each, capped |
| Symbol name or doc matches rare task terms | 8–16 / 3, capped |
| Identifier mentioned in file content | 10 each, capped |
| File name / directory name matches a task term | 12 (25 exact) / 5, capped |
| Content matches rare task keywords | 4–10 each, capped at 40 |
| Registers a route matching the task / declares its handler | 18 / 25 |

Common words (stop words in English, Portuguese, Spanish, French, German; terms present in many files) contribute nothing. Diacritics are folded and plurals lightly stemmed so `autenticação` matches `autenticacao`. Documentation files score at half weight. A file needs at least 20 points to be selected; `Selection confidence` (high / medium / low / none) is shown. Modification time is never used.

Related declarations come from the local import graph: identifiers and `pkg.Name` references used by focus symbols are resolved to declarations in the same package or imported local packages (bounded by `--depth` and a maximum count), plus tests in the same package that mention a focus symbol.

## Architecture

```text
cmd/ctx-slim            entry point (signal handling, wiring)
internal/cli            flags, commands, status output, exit codes
internal/config         options, defaults, validation
internal/discovery      safe repository walk, classification, safe file reads
internal/ignore         .gitignore-style matcher
internal/language       Analyzer interface, file classification, generic fallback
internal/language/golang  Go AST analyzer + route detection
internal/index          reads and redacts files for analysis; selected files are re-read during extraction and checked against their indexed content hash
internal/ranking        task parsing (diagnostics, identifiers) and scoring
internal/graph          go.mod aware package graph, bounded expansion, related tests
internal/extraction     candidate sections with rich→lean variants
internal/packing        budgeted variant selection
internal/tokenizer      Estimator interface + heuristic-v1
internal/security       sensitive files and secret redaction
internal/clipboard      OS adapters behind an interface
internal/rendering      Markdown and JSON, deterministic
internal/pipeline       orchestration (no terminal or clipboard code)
internal/testutil, testfx  shared test helpers
testdata/               fixture projects
```

Business logic has no dependency on terminal output or the clipboard; stages communicate through plain data.

## Development and testing

```bash
gofmt -l .                      # must print nothing
go vet ./...
go test -count=1 ./...
go test -race -count=1 ./...    # needs a C toolchain on some platforms
go build -o ctx-slim ./cmd/ctx-slim
./ctx-slim plan --root testdata/basic-go-project --task "The login endpoint returns HTTP 500"
```

Tests cover scanning (limits, symlinks, permissions, binary files), ignore syntax, Go analysis and route detection (including negative cases), task/diagnostic parsing, ranking scenarios, graph expansion, extraction, budget compliance, determinism, secrets (files, content, task, symlinks, path traversal), token estimation, clipboard adapters (fake executables on a controlled `PATH`, timeouts, failures) and the CLI (exit codes, flag validation). Secret fixtures are assembled at runtime so no credential-shaped strings are committed. Clipboard script fakes and some permission/symlink tests are skipped on Windows; CI runs Ubuntu, Windows and macOS with Go 1.22 and the latest Go.

## Current limitations

- Only **Go** has structural analysis. Other languages get text-based matching and excerpts only.
- Go analysis is syntactic (no type checking): same-package and import references are matched by name, so unusual shadowing can produce a spurious related symbol or miss one. Build tags and multiple modules/`go.work` are not resolved; only the root `go.mod` is read.
- Route detection is conservative and partial; group prefixes and non-literal paths are not resolved.
- `heuristic-v1` is approximate. Budget is a target in estimated tokens, not a guarantee in any model's tokens.
- Secret detection is pattern-based and best-effort (no entropy analysis); unknown token formats can slip through. Review before sharing.
- Ranking is lexical: it does not understand synonyms or semantics beyond term overlap, diacritic folding and light stemming. Vague tasks produce low-confidence or empty selections by design.
- `.ctx-slimignore` is read from the root only; `.gitignore` is not read.
- The scan is bounded (`--max-files`, `--max-scan-bytes`): in huge repositories later files in lexical order may not be analyzed (a warning is shown).
- Windows and macOS builds are cross-compiled and exercised by CI; the clipboard adapters for them are tested through detection logic and encoding tests, not against real clipboards in this repository's automated tests.

## Roadmap

- Dedicated analyzers for TypeScript/JavaScript and Python (the interface is ready).
- Offline model-specific tokenizer profiles.
- Optional entropy-based secret detection and a user-extensible rules file.
- Type-aware Go references (`go/types`) as an opt-in.
- `go.work` / multi-module support; nested ignore files.
- Prebuilt release binaries.

## License

MIT — see [LICENSE](LICENSE).
