# Go-Flow

A human-readable, declarative language that compiles to ordinary Go. Write a
small flow yourself, or ask an external or offline-local LLM to produce one.
Generation never executes code: review and save the validated flow, then run it
explicitly.

This is an initial language implementation, not a general natural-language
understanding system. The requested reference,
[JVM-Flow's GFLOW.md](https://github.com/iTasks/JVM-Flow/blob/main/docs/GFLOW.md),
and its parent repository returned 404 during implementation. Consequently,
compatibility with that specification has **not** been established.

## Quick start

Requires Go 1.22 or newer; the compiler has no third-party dependencies.
From the repository root:

```sh
go install ./cmd/gflow
gflow check examples/total.flow
gflow run examples/total.flow
```

The example prints:

```text
Total:
36
```

```text
flow "Shopping total"
let price be 12
let quantity be 3
let total be price * quantity
expect total == 36
say "Total:"
say total
```

## Language

One statement per line. Blank lines and whole-line `#` or `//` comments are
ignored. Indentation and repeated whitespace are tolerated; keywords are
lowercase. There are no trailing semicolons.

| Statement | Meaning |
| --- | --- |
| `flow "name"` | Optional first statement naming the flow |
| `let name be expression` | Define an immutable binding |
| `set name to expression` | Alias for `let`, **not** reassignment |
| `const name be expression` | English alias for `let`, matching Go's `const` |
| `say expression` / `print expression` | Print a value followed by a newline |
| `expect condition` / `assert condition` | Stop with an error if a boolean condition is false |

Expressions use Go literals, identifiers, arithmetic, comparisons, logical and
bitwise operators, parentheses, `len`, and scalar conversions `int64`, `uint64`,
`float64`, `string`, and `bool`. Strings must be quoted. A binding may reference
only earlier bindings. Bindings are Go constants; arbitrary function calls,
collections, mutation, loops, I/O, and concurrency are not part of the pure
language. For example:

```text
let greeting be "Hello " + "world"
expect len(greeting) > 0
say greeting
say float64(1) / 2
say int64(9223372036854775807)
```

The compiler rejects undefined or duplicate bindings, invalid types, division
by zero, unsupported expressions, and unknown statements. It uses fixed 32-bit
integer sizes when checking implicit output conversions so that validated pure
flows also work on 32-bit targets. Use explicit `int64`/`uint64` for larger
values. Go constant arithmetic avoids host-dependent intermediate integer
overflow. Sources are limited to 1 MiB; pure expressions to 4 KiB, 256 levels of
nesting, and 10,000 nodes per flow. Expanded string constants share a conservative
1 MiB budget, checked before Go type checking. Model responses are size-bounded.

Pure flows have no hidden effects, clocks, randomness, or network access.
Compilation is reproducible: the same source produces the same formatted Go.
Assertions are runtime checks, not proofs of a user's natural-language intent.
An assertion failure stops subsequent statements, but does not undo earlier
output. AI generation itself is probabilistic; reproducibility starts with the
saved, reviewed flow, not with the prompt.

## GitHub language recognition

The repository's `.gitattributes` maps `*.flow` to GitHub's `Go` language
(`*.flow linguist-language=Go`), so GitHub highlights flows with Go keywords.
To use it in another repository, copy that line into its `.gitattributes`.
Use `linguist-language=Go` rather than a custom name, because linguist only
accepts languages it already knows. Highlighting updates after GitHub
re-indexes the repository.

## Default LLM and fallback

`gflow generate` first uses the offline local model when `-local-model` is set.
If no external LLM is configured and generation fails, it prints the options:
use an external endpoint (`-endpoint`), an external LLM CLI (`-llm-cli`), or
another local model (`-local-model` with `-local-cli`). The generated flow is
always checked with `flow.Compile` before it is returned.

## CLI

```sh
gflow compile examples/total.flow                     # Go source on stdout
gflow compile -o /tmp/total.go examples/total.flow     # new source file
gflow build -o /tmp/total examples/total.flow          # standalone executable
gflow run -timeout 30s examples/total.flow
gflow help
```

Flags go before the input filename. `-` reads a flow from stdin. Outputs must be
new files: existing files (including source files) are never overwritten.
`check` builds the generated code without executing it, and `build` produces an
executable without running it. `compile` only needs the library; `check`, `build`,
and `run` require the Go toolchain. Temporary build files are removed.

## AI-assisted intent and grammar correction

The `ai.Generator` uses an external provider when configured, otherwise the
local provider. External failures are reported rather than silently switching
providers. All generated text must pass the pure-language compiler; native Go
is never accepted by the generation command.

### External HTTP model

Configure a complete OpenAI-compatible **chat-completions** endpoint and a
model. Credentials come from the environment, not command-line flags:

```sh
export GFLOW_LLM_ENDPOINT=https://your-provider.example/v1/chat/completions
export GFLOW_LLM_MODEL=your-model
export GFLOW_API_KEY=your-key
gflow generate -prompt "calculate the total for 3 items at 12 each, verify 36" -o total.flow
gflow check total.flow
gflow run total.flow
```

Only explicitly configured endpoints receive prompts. Use HTTPS for remote
providers; HTTP is intended for a trusted local server. Redirects are refused,
and provider error bodies are not echoed to avoid disclosing prompts or secrets.

### External LLM CLI

```sh
gflow generate -llm-cli /path/to/llm -llm-arg your-stdin-mode \
  -prompt "say hello world" -o hello.flow
```

The configured executable receives instructions and the prompt on stdin and
must return only a flow on stdout. Arguments are literal, repeatable values;
Go-Flow does not invoke a shell. Use a CLI that supports noninteractive stdin
input; shell commands and pipes are not executable names.

### Offline local LLM

Install a compatible [llama.cpp](https://github.com/ggml-org/llama.cpp) inference
runtime and an instruction-tuned GGUF model suitable for your device, then:

```sh
export GFLOW_LOCAL_CLI=/path/to/llama-cli
export GFLOW_LOCAL_MODEL=/path/to/instruct-model.gguf
gflow generate -prompt "calcualte six times seven and check it is 42" -o answer.flow
```

With no external provider linked, Go-Flow's local adapter runs the installed
model offline. It does not download models or require an external AI service.
**A trained model and inference binary are not bundled or implemented in pure
Go.** Without them, generation returns a setup error; handwritten flows still
compile and run offline. Model capability, grammar correction, and performance
depend on the chosen model and hardware. This is an integrated local-inference
adapter, not a claim of an embedded, universally portable LLM.

The model is instructed to preserve intent and correct obvious typos. Ambiguous
intent can still produce the wrong *valid* program: review generated source and
add meaningful expectations. Never treat language validation as an AI safety
or correctness guarantee.

## Full Go extensions (trusted code only)

Use quoted `use` imports and package-level declarations between `go` and
`end go`. Call those functions from ordinary flow statements:

```text
flow "Native greeting"
use "strings"
go
func greeting(name string) string {
    return strings.ToUpper("hello " + name)
}
end go
let message be greeting("world")
say message
```

```sh
gflow check -allow-go examples/native.flow
gflow run -allow-go examples/native.flow
```

This escape hatch permits Go libraries, application logic, goroutines, and
platform APIs without growing a second general-purpose programming language.
Native bindings are Go variables initialized once in source order.
`CompileWithOptions` syntax-checks native flows; the CLI's Go build additionally
checks their types and imports. Native `init` functions are disallowed to keep
invocation explicit. `fmt` is already imported by Go-Flow.

**Native Go and configured CLI executables are trusted, not sandboxed.** They
can access files, the network, and processes with your permissions. Native
functions can introduce mutation and nondeterminism, and may restrict platform
support. Timeouts are not an operating-system sandbox. Do not enable native Go
for untrusted source.

## Portability and embedding

Generated pure programs depend only on Go's standard library and work wherever
Go supports the target. Cross-compile a generated program using the usual Go
toolchain:

```sh
gflow compile -o /tmp/total.go examples/total.flow
GOOS=linux GOARCH=arm64 go build -o /tmp/total-arm64 /tmp/total.go
GOOS=js GOARCH=wasm go build -o /tmp/total.wasm /tmp/total.go
```

Browser execution uses Go's matching `wasm_exec.js` runtime and a host page.
The `flow` package is platform-independent and exposes `Parse`, `Compile`, and
`CompileWithOptions` for embedding in a Go service, WASM host, or mobile wrapper:

```go
source, err := flow.Compile(`say "Hello from Go-Flow"`)
```

Mobile apps can embed the compiler through a Go platform binding and compile
trusted application code for the target. A mobile UI, browser host, and on-device
LLM bindings are extension points, not bundled applications. The desktop CLI's
process/toolchain operations are not available inside a browser, and native Go
extensions and LLM runtimes must support the chosen target independently.

## Development

```sh
go test ./flow
go test ./ai
go test ./cmd/gflow
go test ./...
go vet ./...
```

Tests cover syntax/type rejection, stable generation, provider isolation,
bounded AI output, missing local models, CLI compilation/execution, expectation
failures, and output-file preservation. AI tests use test providers rather than
requiring a downloaded model or API credentials.
