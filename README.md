<p align="center">
  <img src="assets/logo.png" alt="ctx-slim logo: a funnel that turns a pile of mixed files into a single file" width="440">
</p>

<h1 align="center">ctx-slim</h1>

<p align="center"><strong>Pack the right code context for AI coding agents.</strong></p>

<p align="center">
  A local-first CLI that ranks what matters for the problem you describe<br>
  and builds a compact, redacted context package. Offline. No AI service involved.
</p>

<p align="center">
  <a href="https://github.com/raul-alberto/ctx-slim/actions/workflows/ci.yml"><img src="https://github.com/raul-alberto/ctx-slim/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI status"></a>
  <img src="https://img.shields.io/github/go-mod/go-version/raul-alberto/ctx-slim" alt="Go version">
  <a href="LICENSE"><img src="https://img.shields.io/github/license/raul-alberto/ctx-slim" alt="MIT license"></a>
</p>

<p align="center">
  <a href="#install"><b>Install</b></a> &nbsp;·&nbsp;
  <a href="#first-run"><b>Usage</b></a> &nbsp;·&nbsp;
  <a href="#example-output">Example</a> &nbsp;·&nbsp;
  <a href="#how-it-works">How it works</a> &nbsp;·&nbsp;
  <a href="#reference">Documentation</a> &nbsp;·&nbsp;
  <a href="#supported-analysis-and-limitations">Limitations</a>
</p>

## The problem

AI coding assistants often get too much (whole files, long logs, generated code, unrelated modules) or too little. ctx-slim builds a **focused context package locally**: you describe the problem, it selects the relevant files and declarations, explains why, and fits everything into a token budget you set.

<p align="center">
  <img src="assets/selection-map.svg" alt="Two grids with one square per file of the ctx-slim repository. Left: all 69 files pasted together. Right: ctx-slim selects 4 files and 1 related declaration for the example task." width="860">
</p>

<p align="center"><sub>One square per file. Real output of <code>ctx-slim plan</code> on this repository (69 files scanned). One example, not a benchmark.</sub></p>

## How it works

```mermaid
flowchart LR
    P["Your project<br/>+ task description"] --> I["1. Index and analyze<br/>safe scan · secret redaction<br/>Go AST · text terms"]
    I --> S["2. Select<br/>rank files · follow local imports<br/>find related tests"]
    S --> K["3. Pack<br/>skeleton · balanced · full<br/>token budget"]
    K --> O["Output<br/>clipboard · stdout · file<br/>Markdown or JSON"]
```

Source files are parsed, never executed, and nothing leaves your machine.

<details>
<summary><b>What each stage does</b></summary>

1. **Index and analyze.** Walks the project without following symlinks or leaving the root, honors `.ctx-slimignore`, never reads files that look like they hold secrets, redacts secret-looking values, then analyzes each file once (Go through `go/parser`, other files as text).
2. **Select.** Extracts file paths, `file:line` diagnostics, identifiers and keywords from your task, scores every file with explicit, deterministic rules, and follows local Go imports to related declarations and tests.
3. **Pack.** Builds complete declarations in several levels of detail and picks the richest mix that fits the token budget. What does not fit is listed, not silently cut.
4. **Output.** Renders Markdown (or JSON) and copies it to the clipboard, prints it, or writes it to a file. Same project and task always produce byte-identical output.

</details>

## Features

| | |
|---|---|
| **Local-first** | No network code is linked into the binary, no API key, no telemetry. Standard library only. |
| **Go structural analysis** | Packages, imports, functions, methods, structs, interfaces, constants, tests and HTTP routes, from the Go AST. |
| **Text analysis for other files** | Path, identifier and keyword matching with line-numbered excerpts. Clearly labeled as text-based in the output. |
| **Explained selection** | Every selected file carries its score and reasons; `plan` previews them without copying anything. |
| **Dependency awareness** | Follows local imports from `go.mod` to the declarations a selected symbol uses, plus related tests, with a bounded depth. |
| **Three extraction modes** | `skeleton` (signatures only), `balanced` (adds relevant bodies and error context), `full` (whole files). |
| **Token budget** | The entire package is fitted to `--budget`, measured with an offline estimator. |
| **Best-effort secret redaction** | Sensitive files are never read; secret-looking values become `[REDACTED: POTENTIAL SECRET]`. |
| **Flexible output** | Markdown or JSON; clipboard (Windows, macOS, Linux), stdout or file. |

## Quick start

### Install

Requires **Go 1.22 or newer** to build. Runs on Windows, Linux and macOS (CI covers all three).

```bash
go install github.com/raul-alberto/ctx-slim/cmd/ctx-slim@latest
```

Or build from source:

```bash
git clone https://github.com/raul-alberto/ctx-slim.git
cd ctx-slim
go build -trimpath -o ctx-slim ./cmd/ctx-slim      # Windows: -o ctx-slim.exe
```

### First run

From your project directory, describe the problem. The package is copied to your clipboard:

```bash
ctx-slim pack --task "The login endpoint returns HTTP 500 when a user submits valid credentials."
```

### Going further

Preview the selection first, then pack from a compiler error or log:

```bash
ctx-slim plan --task "internal/auth/login.go:84:12: undefined: UserSession"
ctx-slim pack --task-file error.log --mode balanced --budget 6000 --context-lines 12 --out ../context.md
```

<details>
<summary><b>More examples</b></summary>

```bash
cat error.log | ctx-slim pack --task-file - --stdout        # read the task from a pipe
ctx-slim pack --task "..." --mode skeleton --budget 3000     # signatures only, small budget
ctx-slim pack --task "..." --exclude "internal/legacy/**"   # leave paths out
ctx-slim pack --task "..." --include "vendor/lib/**"         # re-include a default-excluded path
ctx-slim pack --task "..." --format json --stdout            # machine-readable output
ctx-slim init                                                # create a .ctx-slimignore
```

On a machine without a graphical session (a server, an SSH shell), use `--stdout` or `--out FILE`.

> [!TIP]
> Write `--out` files outside the project, or list them in `.ctx-slimignore`. A file inside the project is scanned like any other file on the next run.

</details>

## Example output

Abridged package for the task above, run on the sample project in [`testdata/basic-go-project`](testdata/basic-go-project). `…` marks omitted parts; all other lines are verbatim output.

````markdown
# ctx-slim Context Package

## Task

The login endpoint returns HTTP 500 when a user submits valid credentials.

## Package Metadata

- Estimated tokens: approximately 3,353 (estimator: heuristic-v1; approximate, model-specific tokenization may differ)
- Budget: 8,000 tokens
- Files selected: 5 of 11 scanned
- Symbols included: 22
- Extraction mode: balanced
- Analysis: Go AST (structural)
- Selection confidence: medium

…

## Relevant Routes

- `POST /login` → `h.Login` — internal/api/routes.go:7 (net/http (ServeMux), heuristic)
- `GET /orders` → `h.ListOrders` — internal/api/routes.go:8 (net/http (ServeMux), heuristic)
- `ANY /health` → `Health` — internal/api/routes.go:9 (net/http, direct)

…

## Source Context

### internal/auth/login.go

#### Service.Login (lines 27–41)

```
  27 | // Login verifies credentials and creates a session.
  28 | func (s *Service) Login(ctx context.Context, email, password string) (*Session, error) {
  29 | 	u, err := s.users.FindByEmail(email)
  30 | 	if err != nil {
  31 | 		return nil, ErrInvalidCredentials
  32 | 	}
  33 | 	if !u.CheckPassword(password) {
  34 | 		return nil, ErrInvalidCredentials
  35 | 	}
  36 | 	sess := &Session{Token: newToken(), UserID: u.ID, ExpiresAt: time.Now().Add(24 * time.Hour)}
  37 | 	if err := s.sessions.Save(sess); err != nil {
  38 | 		return nil, ErrSessionStore
  39 | 	}
  40 | 	return sess, nil
  41 | }
```

…

## Selection Decisions

- `internal/auth/login.go` (score 77): Declares `Login`, the name of a handler registered for route POST /login (matched by name). Content matches task keywords: credential, user, login. File name matches "login". Symbol `ErrInvalidCredentials` name matches task term(s): credential.

…

## Security Notes

- `internal/store/user.go`: 1 potential secret value(s) replaced with [REDACTED: POTENTIAL SECRET] (rules: secret-assignment; lines: 22).
- Secret detection is best-effort; review this package before sharing it.
````

## In action

<p align="center">
  <img src="assets/terminal-pack.svg" alt="Terminal: ctx-slim pack run on the sample project prints 11 files scanned, 5 selected, 22 symbols, about 3,353 estimated tokens of an 8,000 budget, and writes context.md." width="860">
</p>

<details>
<summary><b>Why each file was selected: <code>ctx-slim plan</code></b></summary>

<p align="center">
  <img src="assets/terminal-plan.svg" alt="Terminal: ctx-slim plan lists five selected files with their scores and reasons, related symbols found through imports, and near misses." width="860">
</p>

</details>

<sub>These SVGs are renderings of real ctx-slim v0.1.0 output captured on the bundled sample project, not recordings of a terminal session. Colors were added. The `plan` image also has two minor editorial changes (one line reworded for readability, one redundant summary line removed), so a fresh run differs from it in those two places; the `pack` image is otherwise unedited. Reproduce them with `cd testdata/basic-go-project` and the commands shown in each image.</sub>

## Supported analysis and limitations

| Input | Analysis |
|---|---|
| **Go** | Structural, from the AST: declarations, imports, tests, routes, local import graph. Syntax errors do not abort the run; recoverable declarations are used and a warning is shown. |
| **Other recognized text files** (Python, JavaScript, TypeScript, Rust, Java, C/C++, C#, Ruby, PHP, shell, SQL, YAML, TOML, JSON, Markdown, ...) | Text only: path, identifier and keyword relevance, matching lines, excerpts. No signatures and no relationships. |
| **Binary, generated, data and log files, symlinks** | Skipped, and counted under *Excluded Information*. |

- **Token counts are estimates.** `heuristic-v1` is deterministic and offline, but real tokenizers differ by model. Output says "approximately" and names the estimator. The budget is a target in estimated tokens.
- **Secret detection is best-effort.** It is pattern-based with no entropy analysis and cannot guarantee that every secret is found. Review a package before sharing it.
- **Selection is lexical.** It matches paths, identifiers and keywords; it does not understand semantics. Vague tasks give low-confidence or empty selections by design.

<details>
<summary><b>More limitations</b></summary>

- Go analysis is syntactic (no type checking): references are matched by name, so unusual shadowing can add or miss a related symbol. Only the root `go.mod` is read; `go.work`, multiple modules and build tags are not resolved.
- Route detection is conservative. Only direct `http.Handle*` calls are certain; others are labeled *heuristic*, and router group prefixes are not resolved.
- Scanning is bounded by default (20,000 files, 256 MiB read in total, 512 KiB per file); the `--max-*` flags change the limits and a warning is shown when one is hit.
- `.ctx-slimignore` is read from the project root only. `.gitignore` is not read.
- Clipboard access needs a graphical session on Linux. The Windows and macOS adapters are covered by unit tests for detection and encoding, not by tests against a real clipboard.

</details>

## Reference

<details>
<summary><b>Commands and flags</b></summary>

| Command | Purpose |
|---|---|
| `pack` | Analyze, build the package, copy it to the clipboard (or `--stdout` / `--out`). |
| `plan` | Show ranking, reasons, symbols, estimated size and exclusions. Copies and writes nothing. |
| `init` | Create an example `.ctx-slimignore` (refuses to overwrite without `--force`). |
| `version`, `help [command]` | Print the version, show help. |

Flags for `pack` and `plan` (`-flag` and `--flag` both work):

| Flag | Default | Meaning |
|---|---|---|
| `--task TEXT` / `--task-file FILE` | | The problem description. `-` reads stdin; at most 1 MiB. Use one of the two. |
| `--root DIR` | `.` | Project root. Nothing outside it is read. |
| `--budget N` | `8000` | Token budget for the whole package (minimum 300). |
| `--mode` | `balanced` | `skeleton`, `balanced` or `full`. |
| `--context-lines N` | `10` | Lines of context around reported error locations (0-200). |
| `--depth N` | `1` | Dependency expansion depth (0-5; 0 disables). |
| `--top-files N` | `8` | Maximum number of selected files (1-50). |
| `--include PATTERN` / `--exclude PATTERN` | | Re-include or exclude paths; repeatable. `--include` never overrides secret protection. |
| `--format` | `markdown` | `markdown` or `json`. |
| `--verbose` | off | Extra diagnostics, never secrets. |
| `--max-file-size`, `--max-files`, `--max-depth`, `--max-scan-bytes` | 512 KiB, 20000, 40, 256 MiB | Scan limits. |

`pack` only: `--stdout` prints the package (the summary goes to stderr), `--out FILE` writes it, `--no-clipboard` requires one of those two.

Exit codes: `0` success, `1` runtime error, `2` usage error, `3` package produced but the clipboard failed (it is saved to a temporary file and the path is printed), `130` interrupted. Unknown flags are rejected, never ignored.

</details>

<details>
<summary><b>Extraction modes, token budget and ranking</b></summary>

| Mode | Contains |
|---|---|
| `skeleton` | Signatures, types, constants, imports, routes and test names. No function bodies. |
| `balanced` | Skeleton plus complete bodies of directly relevant functions, the whole function around each reported error line (marked `>`), small related functions and tests, and line-numbered excerpts for non-Go files. |
| `full` | Complete selected files, within the budget; a file that does not fit falls back to its skeleton. |

Partial output is always labeled with its line range, and original line numbers are kept. A declaration is shown completely or as a signature, never silently cut.

**Token budget.** `heuristic-v1` counts roughly one token per 4 bytes of letters, per 3 digits, per punctuation character, per newline and per indentation run, and one per CJK character. Expect errors of tens of percent against any specific model. The estimator sits behind an interface so offline model-specific tokenizers can be added later. Packing reserves the leanest variant of every important section first, then upgrades by priority while budget remains, and searches for the largest content budget whose complete rendered output (metadata and notes included) still fits.

**Ranking** is integer arithmetic over local data: an explicit file path (+100), a `file:line` diagnostic (+40, and the enclosing symbol becomes the focus), declared symbols matching identifiers in the task (50 or 35 each), file and directory name matches, rare keyword matches in content, and routes or handlers matching the task. Stop words in English, Portuguese, Spanish, French and German count for nothing. Modification time is never used. A file needs at least 20 points to be selected, and the package states its selection confidence.

</details>

<details>
<summary><b>Ignore rules and secret protection</b></summary>

**Excluded by default:** `.git`, `.hg`, `.svn`, `node_modules`, `vendor`, `dist`, `build`, `target`, `coverage`, `.next`, `.nuxt`, `.venv`, `venv`, `__pycache__`, `.idea`, `.cache`, `.vscode`, `.gradle`, `.tox`, `.mypy_cache`, `.pytest_cache`; binary, media and archive files; generated files and lock files; data and log files; symlinks; files over the size limit.

**`.ctx-slimignore`** uses a documented subset of `.gitignore` syntax: comments, `*`, `?`, `[abc]`, `**` as a whole path segment, trailing `/` for directories, leading `/` to anchor at the root, and `!` to re-include (a file cannot be re-included when its parent directory is excluded). Nested ignore files are not supported. Invalid patterns are reported as warnings.

**Secrets.** There is deliberately no `--allow-secrets` option.

1. Files that look sensitive are never read: `.env` and `.env.*` (but not `.env.example`), `id_rsa`-style keys, `credentials*`, `secrets*` data files, `*.pem`, `*.key`, `*.p12`, `*.pfx`, `.netrc`, `.npmrc`, `*.tfvars`, Terraform state.
2. Content is redacted before analysis, ranking and output: private key blocks, common cloud and Git hosting tokens, JWTs, Authorization headers, credentials inside URLs, and secret-looking values assigned to names such as `password`, `secret`, `token` or `api_key`. Placeholders and `${ENV}` references are left alone. Line numbers are preserved.
3. The package gets a **Security Notes** section (file, rule names and line numbers, never values), and the task text is redacted as well.

</details>

<details>
<summary><b>Clipboard and troubleshooting</b></summary>

| System | Utility |
|---|---|
| Windows | `clip.exe` (sent as UTF-16 so Unicode survives) |
| WSL | `clip.exe`, then the Linux tools |
| macOS | `pbcopy` |
| Linux, Wayland | `wl-copy` (needs `WAYLAND_DISPLAY`) |
| Linux, X11 | `xclip -selection clipboard`, else `xsel --clipboard --input` (needs `DISPLAY`) |

The utility is launched directly, never through a shell, and no user data goes into its command line. If copying fails, ctx-slim exits with code `3`, explains why, and saves the package to a temporary file. Install `wl-clipboard` or `xclip` if the utility is missing, or use `--stdout` / `--out`.

</details>

<details>
<summary><b>Architecture and development</b></summary>

```text
cmd/ctx-slim              entry point
internal/cli              flags, commands, status output, exit codes
internal/config           options, defaults, validation
internal/discovery        safe repository walk, classification, safe file reads
internal/ignore           .gitignore-style matcher
internal/language         Analyzer interface, file classification, text fallback
internal/language/golang  Go AST analyzer and route detection
internal/index            reads each file once (redact, analyze, term index); re-reads
                          selected files and verifies them against a content hash
internal/ranking          task parsing and scoring
internal/graph            go.mod-aware package graph, bounded expansion, related tests
internal/extraction       candidate sections with rich-to-lean variants
internal/packing          budgeted variant selection
internal/tokenizer        Estimator interface and heuristic-v1
internal/security         sensitive files and secret redaction
internal/clipboard        OS adapters behind an interface
internal/rendering        Markdown and JSON output
internal/pipeline         orchestration (no terminal or clipboard code)
testdata/                 fixture projects used by the tests and the examples above
```

```bash
gofmt -l .                      # must print nothing
go vet ./...
go test -count=1 ./...
go build -o ctx-slim ./cmd/ctx-slim
```

CI runs `go vet`, the tests and a build on Ubuntu, Windows and macOS with Go 1.22 and the latest Go, plus a gofmt check on Linux and the race detector where supported. Secret fixtures in the tests are assembled at runtime, so no credential-shaped strings are committed.

</details>

## Project information

- **License:** [MIT](LICENSE)
- **Version:** `v0.1.0` (`ctx-slim version`)
- **Requirements:** Go 1.22+ to build; no runtime dependencies
- **Issues and releases:** [open an issue](https://github.com/raul-alberto/ctx-slim/issues) · [releases and tags](https://github.com/raul-alberto/ctx-slim/releases)
- **Contributing:** issues and pull requests are welcome. Please run `gofmt -l .`, `go vet ./...` and `go test ./...` first; CI runs the same checks.

<details>
<summary><b>Roadmap</b></summary>

- Dedicated analyzers for TypeScript/JavaScript and Python (the analyzer interface is ready)
- Offline model-specific tokenizer profiles
- Optional entropy-based secret detection
- Type-aware Go references (`go/types`) as an opt-in
- `go.work` and multi-module support, nested ignore files
- Prebuilt release binaries

</details>
