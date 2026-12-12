# AGENTS.md

Repository instructions are canonical in `.github/copilot-instructions.md`.

Before changing compiler or CLI behavior, inspect `README.md` and the package
tests beside the implementation.

## Required commands

```powershell
go build ./...
go test ./...
go vet ./...
```

Use package-focused tests for faster feedback:

```powershell
go test ./flow
go test ./ai
go test ./cmd/gflow
go test ./flow -run '^TestNativeGo$' -count=1
go test ./flow -run '^TestGFlowReadableProgram$' -count=1
go test ./ai -run '^TestGeneratorCompilerValidation$/^native_import$' -count=1
go test ./cmd/gflow -run '^TestCheckAndRun$/^check$' -count=1
```

## Package responsibilities

- `flow`: parsing, validation, type checking, and standalone Go generation.
- `ai`: providers and bounded external/local model execution.
- `cmd/gflow`: CLI parsing, file I/O, temporary builds, cancellation, and
  executable invocation.

Keep `Compile`/`CompileWithOptions` as legacy pure-language APIs and
`CompileGFlow` as the readable-language API. Do not merge their validation or
language budgets.

## Safety and output conventions

- Native Go and `use "path"` require explicit opt-in.
- Native Go and external executables are trusted, not sandboxed.
- Output files must use exclusive creation and must never overwrite existing files.
- HTTP redirects are refused. Credentials and private provider/subprocess output
  must not leak into errors.
- AI generation is valid only through `generate` and requires compiler validation.
