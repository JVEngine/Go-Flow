# Go-Flow repository instructions

## Build, test, and lint

Requires Go 1.22 or newer. The module is `github.com/iTasks/Go-Flow` and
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
  Its lexer/parser, scalar-type inference verifier, and code generator live
  in `gflow_parse.go`, `gflow_check.go`, and `gflow.go`. It verifies the complete
  formatted Go program without executing it; the generated runtime propagates
  failures through calls and recovers them into errors.
- `cmd/gflow` owns file I/O, flags, timeouts, and subprocesses. `compile` emits
  source; `check`, `build`, and `run` compile it with the Go toolchain in an
  OS temporary directory. Only `run` executes the resulting program.
  `generate` constructs an `ai.Generator` whose validation callback calls
  `flow.Compile`, then returns or saves the validated flow, never executing it.
  Canonical `.gflow`/`.jflow` outputs additionally pass `CompileGFlow` so that
  saved generation is accepted by the compiler selected for that extension.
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
  records, and new-language package interop are not implemented.
- Readable bindings and signatures have one inferred scalar type (`int64`,
  `float64`, `string`, `bool`). `let`/`var` are mutable, `const` is immutable;
  assignments cannot change types. Recursive functions are supported, but
  cannot capture program bindings or have polymorphic signatures. Blocks share
  their enclosing function/program scope; definite initialization is checked
  across branches and loops. Whole arithmetic overflow fails, and division
  returns `float64` even for exact quotients.
  Go builtin conversions, `len`, and bitwise operators remain legacy-only.
- The new compiler has separate budgets: 1 MiB source, 4 KiB expressions,
  depth 128, 10,000 syntax nodes, and 8,000,000 inference steps. Generated
  programs bound combined loop/call steps to 1,000,000, call depth to 512,
  and input/text concatenation to 1 MiB.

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
  consistent; AI output must remain pure.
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
