# Go-Flow

A human-readable, declarative language that compiles to ordinary Go. Write a
small flow yourself, or ask an external or offline-local LLM to produce one.
Generation never executes code: review and save the validated flow, then run it
explicitly.

The canonical source extension is `.gflow`. The readable-language milestone
follows the `say`, `let`, `if`, `repeat`, `define`, and `ask` subset of the local
JVM-Flow language reference, with Go-keyword aliases. It is not a full JFlow
implementation: intents, lock files, concurrency, and unrestricted package
imports in the new language remain future work.

## Quick start

Requires Go 1.22 or newer; the compiler has no third-party dependencies.
From the repository root:

```sh
go install ./cmd/gflow
gflow check examples/total.gflow
gflow run examples/total.gflow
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

## Readable GFlow

Readable programs use `.gflow` (or `.jflow` for shared reference examples).
English sentences and Go-keyword aliases express the same operations; they
are not embedded native Go source:

```text
func area(width, height)
  return width * height
end

var result = area(3, 4)
if result >= 10
  say "Area:", result
else
  say "Small area"
end

for 2 times
  say "Ready"
end
```

The English equivalents are `define area with width and height`,
`let result be area(3, 4)`, `otherwise`, and `repeat 2 times`.
`ask "What is your name?" into name` reads text from stdin.
See `examples/milestone.gflow`, `examples/keywords.gflow`, and
`examples/input.gflow` for runnable programs.

Use `-language gflow` to select the new language for stdin. `.flow` files and
stdin without that flag retain the legacy pure language. `-language flow`
selects the legacy compiler explicitly, independently of the extension.
`-allow-go` explicitly selects the existing trusted native extension mode.

| Construct | Supported spellings |
| --- | --- |
| Mutable binding | `let x be expression`, `var x = expression` |
| Immutable binding | `const x be expression`, `const x = expression` |
| Assignment | `set x to expression`, `x = expression`, `increase x by expression`, `decrease x by expression` |
| Output | `say`, `print`, or `show`, followed by comma-separated expressions |
| Input | `ask prompt into name` (always text) |
| Decision | `if condition` ... `otherwise`/`else` ... `end`; `otherwise if`/`else if`; inline `if condition then sentence otherwise sentence` |
| Counted loop | `repeat count times` or `for count times` ... `end` |
| Conditional loop | `repeat while condition`, `while condition`, `repeat until condition`, or `for condition` ... `end` |
| Loop control | `stop`/`break`, `skip`/`continue` |
| Function | `define f with a and b` or `func f(a, b)` ... `end` |
| List | `[1, 2, 3]`, `values[0]` (zero-based indexing) |
| Record | `record Person` ... `end`, `Person(name: "Ada")`, `person.name` |
| Call and return | `f(a, b)`, `call f with a and b`; `return expression`/`give back expression` |
| Assertion | `expect condition` or `assert condition` |
| Function contracts | Leading `requires condition` and `ensures condition` clauses inside a function |
| Source module | `use "./math.gflow" as math` |
| Go package | `use go "strings" as textutil` (explicit allowlist required) |

Keywords are case-insensitive; names are case-sensitive. Arithmetic, comparison,
and logical operators accept symbols and English phrases such as `times`, `plus`, `is at least`, and
`is equal to`. Blocks end with `end`, not Go braces.
Text supports interpolation such as `"Hello, {name}!"`; `\{` escapes a brace.
Go builtin calls (`len` and scalar conversions) and bitwise operators remain
available only through the legacy compiler, selected with `-language flow`.

Bindings, parameters, and returns each have one inferred type: `int64`,
`float64`, `string`, `bool`, a homogeneous list of one of those types, or a
named record type.
Assignments cannot change a binding's type, and calls cannot specialize a
function to multiple signatures.
Functions may recurse but do not capture program bindings. Returning functions
must return on every verified path. Blocks share their enclosing function's
scope; declarations in a loop are not guaranteed initialized after the loop.

Functions may declare optional preconditions and postconditions at the start
of the body:

```text
define positive(value)
  requires value > 0
  ensures result > 0
  return value
end
```

Source modules are relative `.gflow` files. Their exported functions and records
are accessed through the declared namespace; private declarations remain
internal. Module cycles are rejected. The embeddable API
`CompileGFlowWithOptions` accepts a resolver callback which returns a stable
module identity and source text. The CLI resolves paths relative to the
importing file and confines them to the root source directory.

Go package imports require explicit permission. The compiler API accepts
`GFlowOptions.GoPackages`; the CLI uses repeatable `-go-package path` flags:

```text
use go "strings" as textutil
say textutil.ToUpper("hello")
```

Only exported package functions with fixed scalar parameters and exactly one
scalar result (`int64`, `float64`, `string`, or `bool`) are callable. The
allowlist controls package imports, not function effects: explicitly allowed Go
functions are trusted and are not sandboxed. Native Go blocks remain separate
and require the legacy `-allow-go` option.

Every `requires` condition is checked before the body; every `ensures` condition
is checked on every return, with `result` bound to the returned value. Contract
conditions may use parameters, `result` in postconditions, and scalar
expressions, but may not call functions. They fail with a line-numbered runtime
error if false. This restriction keeps contracts free of function-call effects.

```text
let values be [10, 20, 30]
say values[0]  # 10
```

Lists are immutable values: reassigning a binding replaces the list, and
index assignment is not supported. Indexing starts at zero and fails with a
line-numbered runtime error when out of bounds. List literals must contain
elements of the same scalar type; nested lists are not supported. An empty
literal `[]` requires a context that determines its element type, such as a
typed library return. List equality, direct list output, and list concatenation
are not supported in this milestone.

Records are named immutable values with scalar fields:

```text
record Person
  name: text
  age: whole
end

let person be Person(name: "Ada", age: 37)
say person.name, person.age
```

Record type names begin with an uppercase letter. Fields are `whole`, `decimal`,
`text`, or `boolean`; nested records and record lists are not supported.
Constructors require every field exactly once by name, in any order. Field access
uses an immediately adjacent dot and identifier (`person.name`); use whitespace
around sentence-separating periods where they could be confused with field
access. Record fields cannot be assigned individually; replacing a mutable
binding replaces the whole value. Records use nominal types, so distinct record
declarations are incompatible even when their fields match.

Whole-number overflow fails rather than wrapping. Division returns `float64`,
including exact integer quotients; exact quotients that cannot be represented
without precision loss fail. This is a documented difference from JFlow's
whole-number result for exact division.

Compilation never executes the program. The new compiler bounds source to
1 MiB, expressions to 4 KiB, nesting to 128, syntax nodes to 10,000, and type
inference work to 8,000,000 steps. Generated programs also bound combined
loop/function work to 1,000,000 steps, call depth to 512, and input/text
concatenation to 1 MiB. These limits are not an operating-system sandbox.
Each list is limited to 65,536 elements and 1 MiB of combined text elements.

## Legacy pure language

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

The repository's `.gitattributes` maps `*.gflow` and legacy `*.flow` to GitHub's
`Go` language (`*.gflow linguist-language=Go`), so GitHub highlights flows with Go keywords.
To use it in another repository, copy that line into its `.gitattributes`.
Use `linguist-language=Go` rather than a custom name, because linguist only
accepts languages it already knows. Highlighting updates after GitHub
re-indexes the repository.

## Default LLM and fallback

`gflow generate` uses an external provider when configured, otherwise the
offline local model when `-local-model` is set.
If no external LLM is configured and generation fails, it prints the options:
use an external endpoint (`-endpoint`), an external LLM CLI (`-llm-cli`), or
another local model (`-local-model` with `-local-cli`). Generated source is
checked by the compiler selected for its language before it is returned.

## CLI

```sh
gflow compile examples/total.gflow                    # Go source on stdout
gflow compile -o total.go examples/total.gflow         # new source file
gflow build examples/total.gflow                      # examples/total or total.exe
gflow build -o total-app examples/total.gflow          # explicit executable path
gflow run -timeout 30s examples/total.gflow
gflow help
```

Flags go before the input filename. `-` reads a flow from stdin. Outputs must be
new files: existing files (including source files) are never overwritten.
`build` defaults to the source path without its extension (`.exe` on Windows);
building from stdin requires `-o`.
`check` builds the generated code without executing it, and `build` produces an
executable without running it. `compile` only needs the library; `check`, `build`,
and `run` require the Go toolchain. Temporary build files are removed.

## AI-assisted intent and grammar correction

The `ai.Generator` uses an external provider when configured, otherwise the
local provider. External failures are reported rather than silently switching
providers. All generated text must pass the pure-language compiler; native Go
is never accepted by the generation command.

Generation is enabled by default only for the explicit `generate` command.
Use `gflow generate -ai=false` to disable it; this fails before reading a prompt
or contacting a provider. `-ai=true` enables it. `check`, `compile`, `build`, and
`run` never invoke AI, regardless of the flag. Generated programs remain in the
legacy pure subset by default. Select readable-language generation with
`-language gflow`, or save to `.gflow`/`.jflow` to select it automatically.
Readable generation uses only `CompileGFlow`; it can produce supported readable
constructs such as mutable bindings and loops without passing through the
separate legacy compiler. Select `-language flow` to keep legacy generation
even when the output filename has a readable-language extension.

```sh
gflow generate -language gflow -prompt "add two to 40 and show the answer" -o answer.gflow
```

### External HTTP model

Configure a complete OpenAI-compatible **chat-completions** endpoint and a
model. Credentials come from the environment, not command-line flags:

```sh
export GFLOW_LLM_ENDPOINT=https://your-provider.example/v1/chat/completions
export GFLOW_LLM_MODEL=your-model
export GFLOW_API_KEY=your-key
gflow generate -prompt "calculate the total for 3 items at 12 each, verify 36" -o total.gflow
gflow check total.gflow
gflow run total.gflow
```

Only explicitly configured endpoints receive prompts. Use HTTPS for remote
providers; HTTP is intended for a trusted local server. Redirects are refused,
and provider error bodies are not echoed to avoid disclosing prompts or secrets.

### External LLM CLI

```sh
gflow generate -llm-cli /path/to/llm -llm-arg your-stdin-mode \
  -prompt "say hello world" -o hello.gflow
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
gflow generate -prompt "calcualte six times seven and check it is 42" -o answer.gflow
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
gflow check -allow-go examples/native.gflow
gflow run -allow-go examples/native.gflow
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
gflow compile -o /tmp/total.go examples/total.gflow
GOOS=linux GOARCH=arm64 go build -o /tmp/total-arm64 /tmp/total.go
GOOS=js GOARCH=wasm go build -o /tmp/total.wasm /tmp/total.go
```

Browser execution uses Go's matching `wasm_exec.js` runtime and a host page.
The `flow` package is platform-independent and exposes `CompileGFlow` for the
readable language, `CompileGFlowLibrary` for an importable Go package, and
`Parse`, `Compile`, and `CompileWithOptions` for the legacy language:

```go
source, err := flow.Compile(`say "Hello from Go-Flow"`)
```

For machine-readable errors from the readable compiler, use
`CompileGFlowWithDiagnostics`. It returns the usual error plus a diagnostic
with a stable phase code (`gflow.lex`, `gflow.parse`, `gflow.validate`,
`gflow.check`, or `gflow.generate`). Source ranges cover the affected source
line, use half-open UTF-8 byte offsets, and report one-based line and
Unicode-code-point columns:

```go
_, diagnostics, err := flow.CompileGFlowWithDiagnostics(source)
if err != nil {
    for _, diagnostic := range diagnostics {
        fmt.Printf("%s at %+v: %s\n", diagnostic.Code, diagnostic.Range, diagnostic.Message)
    }
}
```

### Calling GFlow from Go

Library mode is separate from standalone programs. Declare exported functions
and any Go functions they need using typed signatures:

```text
# greeting.gflow
host Upper(value: text) returns text

export define Greet(name: text) returns text
  return "Hello, " joined with Upper(name)
end
```

In a Go module, create a `greeting` directory and generate the package:

```powershell
gflow compile -package greeting -o greeting\greeting.go greeting.gflow
```

Alternatively, an application or build tool can call
`flow.CompileGFlowLibrary(source, "greeting")` to obtain the generated Go
source. Compilation does not execute it. Replace the import path below with
your module path:

```go
import (
    "context"
    "fmt"
    "strings"

    "example.com/app/greeting"
)

bindings := greeting.Bindings{
    Upper: func(ctx context.Context, value string) (string, error) {
        return strings.ToUpper(value), nil
    },
}
message, err := greeting.Greet(context.Background(), bindings, "Ada")
if err != nil {
    return err
}
fmt.Println(message) // Hello, ADA
```

Tooling can retrieve the same type-checked signatures without generating Go:

```go
signatures, err := flow.InspectGFlowLibrary(source)
if err != nil {
    return err
}
for _, signature := range signatures {
    fmt.Println(signature.Name, signature.Parameters, signature.Result, signature.Exported, signature.Host)
}
```

Signatures are returned in source order. Parameter and result types use the
language names `whole`, `decimal`, `text`, `boolean`, `list of` those types, or
the declared record name; `void` marks a function with no return value. `Exported` identifies
public Go functions and `Host` identifies required Go bindings.

For a complete runnable example from the repository root:

```powershell
New-Item -ItemType Directory -Force examples\library\greeting | Out-Null
go run .\cmd\gflow compile -package greeting -o examples\library\greeting\greeting.go examples\library\greeting.gflow
go run examples\library\main.go
```

It prints `Hello, ADA` and `Total: 22.00`. The generated file is ignored by
Git; remove it before running the compile command again because output files
are never overwritten.

Library signatures use `whole` (`int64`), `decimal` (`float64`), `text`
(`string`), and `boolean` (`bool`). `list of whole`, `list of decimal`,
`list of text`, and `list of boolean` map to Go slices of those types. Named
record types map to Go structs; language field names are exported by uppercasing
their first character. Records and lists are copied and validated at each host
or export boundary; Go callers must not mutate a slice concurrently while the
call is copying it. Record fields are scalar and record values are passed by
value. Text across a record's fields is limited to 1 MiB combined, and decimal
fields must be finite. Exported and host function names must start with an
uppercase letter. Every export receives a non-nil `context.Context` and a
`Bindings` value and returns its result plus `error`. Missing host bindings,
host errors, runtime failures, and cancellation are returned to Go; wrapped
host errors support `errors.Is`. Each call has independent execution budgets.
Text and decimal values crossing the boundary are checked against the language's
text and finite-number limits.

Library top level permits an optional flow header, source imports, record
declarations, functions, and host declarations. `say` and `ask` are unavailable in library
functions; provide explicit host bindings for I/O instead. Cancellation is cooperative: GFlow
checks the context at function and loop steps and around host calls, but cannot
interrupt a host function that ignores its context. Host functions are trusted
Go code, not sandboxed. Standalone `CompileGFlow`, CLI execution, legacy
compilation, and AI generation retain their existing behavior.

Mobile apps can embed the compiler through a Go platform binding and compile
trusted application code for the target. A mobile UI, browser host, and on-device
LLM bindings are extension points, not bundled applications. The desktop CLI's
process/toolchain operations are not available inside a browser, and native Go
extensions and LLM runtimes must support the chosen target independently.

## Language roadmap

Go-Flow aims to let AI tools translate flexible intent into a small, verifiable
language that interoperates directly with Go. The compiler must not silently
guess ambiguous semantics or call an AI provider.

1. **Go integration:** generate importable packages with typed scalar, list, and
   named-record exports and explicit host bindings; richer types and effect
   handling remain future work.
2. **AI tooling:** readable-language generation, verified machine-readable
   library signatures, and structured GFlow compiler diagnostics with source
   ranges are available.
3. **Contracts:** optional pure `requires`/`ensures` conditions are checked at
   function entry and on every return.
4. **Data and composition:** homogeneous immutable scalar lists, named scalar
   records, and their Go mappings are available; modules and capability
   discovery remain future work.

## Development

```sh
go test ./flow
go test ./ai
go test ./cmd/gflow
go test ./...
go vet ./...
go build ./...
go test ./flow -run '^TestGFlowReadableProgram$' -count=1
go test ./cmd/gflow -run '^TestGFlowLanguageSelection$/^program\.gflow$' -count=1
```

Tests cover syntax/type rejection, stable generation, provider isolation,
bounded AI output, missing local models, CLI compilation/execution, expectation
failures, and output-file preservation. AI tests use test providers rather than
requiring a downloaded model or API credentials.
