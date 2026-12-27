# Go-Flow repository instructions

## Build, test, and lint

Requires Go 1.22 or newer. The module is `github.com/JVEngine/Go-Flow` and
uses only the standard library. Run commands from the repository root:

```powershell
go build ./...
go install ./cmd/gflow
go test ./...
go vet ./...
```

Run a package's tests with `go test ./flow`, `go test ./ai`, or
`go test ./cmd/gflow`. Select an individual test or subtest with an anchored
`-run` expression; `-count=1` bypasses cached results:

```powershell
go test ./flow -run '^TestNativeGo$' -count=1
go test ./flow -run '^TestGFlowReadableProgram$' -count=1
go test ./ai -run '^TestGeneratorCompilerValidation$/^native_import$' -count=1
go test ./cmd/gflow -run '^TestCheckAndRun$/^check$' -count=1
```

Exercise the CLI directly without installing it:

```powershell
go run ./cmd/gflow check examples\total.gflow
go run ./cmd/gflow run examples\keywords.gflow
go run ./cmd/gflow check -allow-go examples\native.gflow
```

CLI flags must precede the input filename; `-` reads source from stdin.
`.gflow` is canonical; `.jflow` uses the same readable compiler. `.flow` and
stdin retain the legacy compiler unless `-language gflow` is specified.
`build file.gflow` creates the source basename executable (`.exe` on Windows);
stdin builds require `-o`. All outputs must be new files.
README.md contains the language reference, CLI usage, and provider configuration.

## Architecture

- `flow` is the embeddable, platform-independent compiler. `Parse` produces a
  `Program` containing ordered statements, imports, and native declarations.
  `Compile` delegates to `CompileWithOptions` with pure-language defaults.
  Parsing validates expressions through Go's AST; pure compilation additionally
  uses `go/types`. Code generation emits a standalone standard-library-only
  Go program with `main` and `runFlow`, formatted by `go/format`.
  `CompileGFlow` is the readable-language entry point used for `.gflow` and
  `.jflow`. Keep it separate from `Compile`, which remains the restricted
  validation boundary for AI-generated programs and legacy `.flow` files.
  Its lexer/parser, type inference verifier, and code generator live
  in `gflow_parse.go`, `gflow_check.go`, and `gflow.go`. It verifies the complete
  formatted Go program without executing it; the generated runtime propagates
  failures through calls and recovers them into errors. `CompileGFlowWithDiagnostics`
  returns structured phase codes and line-level source ranges without changing
  the existing `CompileGFlow` error contract.
  `CompileGFlowLibrary` separately emits an importable package with typed
  exports and explicit host bindings; `InspectGFlowLibrary` returns those
  verified signatures in source order. Library mode disallows direct `say`/`ask`
  and top-level executable statements.
- `cmd/gflow` owns file I/O, flags, timeouts, and subprocesses. `compile` emits
  source; `check`, `build`, and `run` compile it with the Go toolchain in an
  OS temporary directory. Only `run` executes the resulting program.
  `generate` constructs an `ai.Generator` whose validation callback calls
  `flow.Compile` for legacy output or `CompileGFlow` for readable output, then
  returns or saves the validated flow, never executing it. Explicit
  `-language gflow` and `.gflow`/`.jflow` output select readable generation;
  legacy generation remains the default.
- Package boundaries: keep language parsing/checking/generation in `flow`, HTTP/
  CLI/local-model adaptation in `ai`, and user-facing I/O and process control in
  `cmd/gflow`. The packages use only the Go standard library; do not add third-party
  dependencies to solve a library problem already expressible in that boundary.
- `ai` adapts explicitly configured HTTP chat-completions endpoints, external
  CLI executables, and installed local llama.cpp/GGUF models behind `Provider`.
  `Generator` selects the external provider when configured, otherwise local;
  external failures never trigger fallback. It removes a surrounding Markdown
  fence and requires a validation callback before returning generated text.
  The local adapter does not download or bundle models.

## Language and execution conventions

- The readable milestone covers bindings, output, decisions, loops, functions,
  and interactive text input following JFlow's subset. Go keywords are aliases
  for readable sentences, not permission to inject native source: `var`/`let`,
  `func`/`define`, `else`/`otherwise`, and `for`/`repeat`. Canonical examples
  include both English and Go-keyword spellings. Do not claim full JFlow or
  full Go syntax compatibility; intent resolution, lock files, concurrency,
  and unrestricted package imports are not implemented. Relative `.gflow`
  module imports and explicitly allowlisted Go scalar functions are supported.
- Readable bindings and signatures have one inferred scalar type (`int64`,
  `float64`, `string`, `bool`) or a homogeneous immutable list of a scalar.
  Named records also support scalar fields. Record fields are immutable, record
  types are nominal, and named constructors require every field exactly once.
  Adjacent `identifier.field` periods mean field access; preserve whitespace
  when a period is a sentence separator. Library records map to exported Go
  structs with copied values and text/finite-number validation at host/export
  boundaries. Relative module imports expose only exported functions and
  records through namespaces. Go imports require explicit `GFlowOptions.GoPackages`
  or CLI `-go-package` allowlisting and support only exported scalar functions.
  Lists map to Go slices and are copied and validated at those boundaries.
  `let`/`var` are mutable, `const` is immutable;
  assignments cannot change types. Recursive functions are supported, but
  cannot capture program bindings or have polymorphic signatures. Blocks share
  their enclosing function/program scope; definite initialization is checked
  across branches and loops. Optional `requires` and `ensures` clauses run at
  function entry and on every return; contracts may reference parameters and
  postcondition `result`, but cannot call functions. Whole arithmetic overflow
  fails, and division returns `float64` even for exact quotients.
  Go builtin conversions, `len`, and bitwise operators remain legacy-only.
- The new compiler has separate budgets: 1 MiB source, 4 KiB expressions,
  depth 128, 10,000 syntax nodes, and 8,000,000 inference steps. Generated
  programs bound combined loop/call steps to 1,000,000, call depth to 512,
  and input/text concatenation to 1 MiB. Lists are limited to 65,536 elements
  and 1 MiB of combined text elements.

- In the legacy pure compiler, normalize aliases into existing statement kinds:
  `set ... to` and
  `const ... be` mean `let`, `print` means `say`, and `assert` means `expect`.
  `set` is not reassignment. Bindings reference only earlier bindings and are
  emitted as Go constants in pure mode, variables initialized once in native
  mode. Preserve source line numbers for diagnostics.
- Legacy pure expression support is deliberately restricted to literals, earlier
  bindings, operators, `len`, and the scalar conversions `int64`, `uint64`,
  `float64`, `string`, and `bool`. Changes must keep parser validation,
  type checking, generated code, `ai.SystemInstruction`, and README examples
  consistent; legacy AI output must remain pure. Readable generation uses
  `ai.GFlowSystemInstruction` and the readable compiler.
- AI generation is only performed by `generate`. `-ai=false` disables it
  before prompt input or provider invocation; `-ai=true` enables it. Neither
  setting permits models to run during compile/check/build/run.
- Legacy pure type checking uses fixed `gc/386` sizes, not host sizes, so implicit
  output conversions remain valid on 32-bit targets. Explicit `int64`/`uint64`
  conversions permit larger values. Compilation must stay deterministic and
  must never execute source or invoke providers.
- Preserve the legacy resource limits before type checking: 1 MiB source,
  4 KiB pure
  expressions, nesting depth 256, 10,000 expression nodes per flow, and a shared
  conservative 1 MiB expanded-string budget.
- Native `go` blocks and quoted `use` imports require explicit `Options.AllowGo`
  or CLI `-allow-go`; `generate` rejects that flag. Native compilation checks
  syntax only; CLI Go builds check types and imports. Native declarations are
  package-level, `init` functions are rejected, and `fmt` is already provided.
  Native code and configured executables are trusted, not sandboxed.
- Legacy expectations are runtime checks: failure returns an error with flow name,
  source line, and expression, then exits nonzero without a panic stack trace.
  Later statements do not run; earlier output is not rolled back.
- Output files use exclusive creation, never overwriting existing files.
  Keep context cancellation, bounded input/provider output, temporary-file
  cleanup, and direct executable invocation with literal arguments. HTTP
  redirects are refused, and errors must not expose credentials, provider
  response bodies, private prompts, or subprocess stderr.
- Tests live beside their packages. CLI tests call `command` with injected
  readers/writers and exercise real Go builds. AI tests use fake providers,
  `httptest`, and the test executable itself as a portable subprocess through
  `helperCLI`/`TestCLIHelper`; no API credentials or downloaded model is needed.
- When changing a language construct or expression rule, inspect and keep aligned
  `flow/gflow_parse.go`, `flow/gflow_check.go`, `flow/gflow.go`, and their
  readable tests for GFlow. For legacy pure syntax/type generation, inspect
  `flow/flow.go`, `flow/flow_test.go`, `ai.SystemInstruction`, and README examples
  together. CLI language selection, output policy, timeouts, and native-Go
  handling belong in `cmd/gflow/main.go` and `cmd/gflow/main_test.go`.

## AI tool integration

- Treat this file as the repository-specific source of truth for GitHub Copilot.
  Keep it concise enough for automatic prompt context; add durable conventions
  here, not session-specific tasks or credentials.
- When adding a shared instruction file for another AI tool, link or mirror only
  this repository's verified architecture and command rules. Tool-specific files
  should add tool behavior, not duplicate or contradict language semantics:
  `AGENTS.md` for Codex/Jules/OpenCode, `CLAUDE.md` for Claude Code,
  `.cursor/rules/` for Cursor, `.windsurfrules` for Windsurf,
  `CONVENTIONS.md` or `AIDER_CONVENTIONS.md` for Aider, and
  `.clinerules` or `.cline_rules/` for Cline.
- If instructions are duplicated across tools, preserve one canonical copy in
  `.github/copilot-instructions.md` and review cross-tool copies whenever CLI,
  compiler, resource-limit, or provider behavior changes.
- MCP servers are optional integrations, not repository dependencies. Expose only
  read/review tools needed for a workflow, avoid granting file mutation or
  credential access unless the task requires it, and never place API keys or
  provider response data in instruction files. This standard-library Go CLI does
  not require a browser or database MCP server for normal development.
- The GitHub MCP project configuration is shared through `.vscode/mcp.json`,
  `.cursor/mcp.json`, `.mcp.json`, and `.codex/config.toml`. These files point to
  the hosted GitHub server and contain no credentials. Codex reads
  `GITHUB_PAT_TOKEN` from the environment. Cursor and clients that require a PAT
  may need equivalent host-specific authentication after opening the project;
  configure it in user settings or environment variables, not in committed files.
