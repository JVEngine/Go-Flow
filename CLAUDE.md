# CLAUDE.md

Use `.github/copilot-instructions.md` as the repository-wide source of truth.

## Commands

```powershell
go build ./...
go test ./...
go vet ./...
go test ./flow -run '^TestGFlowReadableProgram$' -count=1
go test ./ai -run '^TestGeneratorCompilerValidation$/^native_import$' -count=1
go test ./cmd/gflow -run '^TestCheckAndRun$/^check$' -count=1
```

## Architecture

- `flow` contains legacy and readable compilation; `CompileGFlow` is separate
  from the legacy `Compile`/`CompileWithOptions` validation boundary.
- `cmd/gflow` owns CLI flags, I/O, Go subprocesses, output exclusivity, and
  language selection.
- `ai` adapts external HTTP/CLI providers and installed local llama.cpp models.
- `.gflow`/`.jflow` use the readable compiler; `.flow` and stdin default to the
  legacy compiler unless `-language gflow` is explicit.

## Change rules

- Generated Go must remain standard-library-only unless `Options.AllowGo` or
  `-allow-go` is explicitly used. Native Go and configured executables are trusted.
- Keep GFlow parser, checker, generator, and tests aligned. Keep legacy syntax,
  `ai.SystemInstruction`, and README examples aligned.
- Never execute AI output or invoke providers from compile/check/build/run.
- AI tests must use fake providers, `httptest`, or `TestCLIHelper`; do not require
  credentials or downloaded models.
