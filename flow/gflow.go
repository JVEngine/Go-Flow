package flow

import (
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// GFlowModuleResolver resolves one relative source import from its importing
// module and returns a stable module name and source text.
type GFlowModuleResolver func(from, importPath string) (moduleName, source string, err error)

// GFlowOptions configures source-module and explicitly allowlisted Go imports.
type GFlowOptions struct {
	SourceName    string
	ResolveModule GFlowModuleResolver
	GoPackages    []string
}

type gfDiagnosticError struct {
	code string
	err  error
}

func (e gfDiagnosticError) Error() string { return e.err.Error() }
func (e gfDiagnosticError) Unwrap() error { return e.err }

func gfWrapDiagnosticError(code string, err error) error {
	var diagnostic gfDiagnosticError
	if errors.As(err, &diagnostic) {
		return err
	}
	return gfDiagnosticError{code: code, err: err}
}

func gfDiagnostic(source string, err error) GFlowDiagnostic {
	diagnostic := GFlowDiagnostic{Code: "gflow.compile", Message: err.Error()}
	var coded gfDiagnosticError
	if errors.As(err, &coded) {
		diagnostic.Code = coded.code
	}
	line, message, ok := gfErrorLine(err.Error())
	if !ok {
		return diagnostic
	}
	diagnostic.Message = message
	rangeValue, ok := gfLineRange(source, line)
	if ok {
		diagnostic.Range = &rangeValue
	}
	return diagnostic
}

func gfErrorLine(message string) (int, string, bool) {
	if !strings.HasPrefix(message, "line ") {
		return 0, message, false
	}
	lineText, detail, ok := strings.Cut(strings.TrimPrefix(message, "line "), ": ")
	if !ok {
		return 0, message, false
	}
	line, err := strconv.Atoi(lineText)
	if err != nil || line < 1 {
		return 0, message, false
	}
	return line, detail, true
}

func gfLineRange(source string, targetLine int) (GFlowSourceRange, bool) {
	offset, line := 0, 1
	for offset <= len(source) {
		end := strings.IndexByte(source[offset:], '\n')
		lineEnd := len(source)
		if end >= 0 {
			lineEnd = offset + end
		}
		contentEnd := lineEnd
		if contentEnd > offset && source[contentEnd-1] == '\r' {
			contentEnd--
		}
		if line == targetLine {
			content := source[offset:contentEnd]
			columnEnd := len([]rune(content)) + 1
			return GFlowSourceRange{
				Start:       offset,
				End:         contentEnd,
				StartLine:   line,
				StartColumn: 1,
				EndLine:     line,
				EndColumn:   columnEnd,
			}, true
		}
		if end < 0 {
			break
		}
		offset = lineEnd + 1
		line++
	}
	return GFlowSourceRange{}, false
}

// CompileGFlow compiles the readable .gflow milestone to standalone, typed Go.
// It supports scalar values, mutable let/var and immutable const bindings,
// say, ask, if, counted/conditional repeat, functions, and loop control.
// Go keywords are sentence aliases, never native Go. Compilation checks syntax,
// definite initialization, function contracts and types without executing the program.
//
// Bindings and function signatures have one inferred scalar, list, or record type. Functions
// accept parameters but do not capture program bindings. Whole arithmetic is
// checked int64; division has float64 results, including exact quotients.
// Exact whole quotients that lose precision in float64 fail rather than round.
// Intents, native interop and concurrency are not supported in this standalone
// mode. CompileGFlowLibrary provides explicit host bindings.
// Compile and Parse retain their separate, legacy pure-language semantics.
func CompileGFlow(source string) (string, error) {
	return compileGFlow(source, "", false)
}

// CompileGFlowWithOptions compiles readable GFlow with explicit import access.
func CompileGFlowWithOptions(source string, options GFlowOptions) (string, error) {
	return compileGFlowWithOptions(source, "", false, options)
}

// GFlowSourceRange is a half-open source range. Offsets are UTF-8 byte offsets;
// line and column values are one-based, with columns counting Unicode code points.
type GFlowSourceRange struct {
	Start       int `json:"start"`
	End         int `json:"end"`
	StartLine   int `json:"startLine"`
	StartColumn int `json:"startColumn"`
	EndLine     int `json:"endLine"`
	EndColumn   int `json:"endColumn"`
}

// GFlowDiagnostic describes one compiler error and its source location when
// the error can be associated with a source line.
type GFlowDiagnostic struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Range   *GFlowSourceRange `json:"range,omitempty"`
}

// CompileGFlowWithDiagnostics compiles readable GFlow and returns the first
// compiler diagnostic on failure. The returned error retains the same message
// as CompileGFlow for compatibility.
func CompileGFlowWithDiagnostics(source string) (string, []GFlowDiagnostic, error) {
	generated, err := CompileGFlow(source)
	if err != nil {
		return "", []GFlowDiagnostic{gfDiagnostic(source, err)}, err
	}
	return generated, nil, nil
}

// CompileGFlowLibrary generates an importable Go package with typed exports
// and explicitly supplied host functions. It does not execute the source.
func CompileGFlowLibrary(source, packageName string) (string, error) {
	if !token.IsIdentifier(packageName) || packageName == "_" || packageName == "main" {
		return "", fmt.Errorf("library package name must be a non-main Go identifier")
	}
	return compileGFlow(source, packageName, true)
}

// CompileGFlowLibraryWithOptions compiles a library with explicit import access.
func CompileGFlowLibraryWithOptions(source, packageName string, options GFlowOptions) (string, error) {
	if !token.IsIdentifier(packageName) || packageName == "_" || packageName == "main" {
		return "", fmt.Errorf("library package name must be a non-main Go identifier")
	}
	return compileGFlowWithOptions(source, packageName, true, options)
}

// GFlowParameter describes a typed function parameter in a GFlow library.
type GFlowParameter struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// GFlowSignature describes a verified library function or host binding.
type GFlowSignature struct {
	Name       string           `json:"name"`
	Parameters []GFlowParameter `json:"parameters"`
	Result     string           `json:"result"`
	Exported   bool             `json:"exported"`
	Host       bool             `json:"host"`
}

// InspectGFlowLibrary returns verified function signatures in source order.
// It applies the same source-level validation as CompileGFlowLibrary without
// generating Go.
func InspectGFlowLibrary(source string) ([]GFlowSignature, error) {
	return InspectGFlowLibraryWithOptions(source, GFlowOptions{})
}

// InspectGFlowLibraryWithOptions inspects signatures using explicit imports.
func InspectGFlowLibraryWithOptions(source string, options GFlowOptions) ([]GFlowSignature, error) {
	checked, err := analyzeGFlowWithOptions(source, true, options)
	if err != nil {
		return nil, err
	}
	signatures := make([]GFlowSignature, 0, len(checked.ordered))
	for _, function := range checked.ordered {
		signature := GFlowSignature{
			Name:     function.name,
			Result:   gfLanguageTypeName(function.result),
			Exported: function.exported,
			Host:     function.host,
		}
		for _, parameter := range function.params {
			signature.Parameters = append(signature.Parameters, GFlowParameter{
				Name: parameter.name,
				Type: gfLanguageTypeName(parameter.typ),
			})
		}
		signatures = append(signatures, signature)
	}
	return signatures, nil
}

func analyzeGFlow(source string, library bool) (*gfChecker, error) {
	return analyzeGFlowWithOptions(source, library, GFlowOptions{})
}

func analyzeGFlowWithOptions(source string, library bool, options GFlowOptions) (*gfChecker, error) {
	tokens, err := gfLex(source)
	if err != nil {
		return nil, gfWrapDiagnosticError("gflow.lex", err)
	}
	p := &gfParser{tokens: tokens, library: library}
	body, err := p.block(true)
	if err != nil {
		return nil, gfWrapDiagnosticError("gflow.parse", err)
	}
	body, goPackages, moduleFunctions, moduleRecords, err := gfResolveImports(body, options, len(source))
	if err != nil {
		return nil, gfWrapDiagnosticError("gflow.import", err)
	}
	statements := 0
	for _, s := range body {
		if s.kind != "flow" {
			statements++
		}
	}
	if statements == 0 {
		err := errors.New("gflow must contain at least one statement")
		return nil, gfWrapDiagnosticError("gflow.validate", err)
	}
	if library {
		exports := 0
		for _, s := range body {
			if s.kind != "flow" && s.kind != "define" && s.kind != "host" && s.kind != "record" {
				err := gfError(s.line, "library top level only permits function and host declarations")
				return nil, gfWrapDiagnosticError("gflow.validate", err)
			}
			if s.kind == "record" && s.name == "Bindings" {
				err := gfError(s.line, "record name %q is reserved for host bindings", s.name)
				return nil, gfWrapDiagnosticError("gflow.validate", err)
			}
			if s.exported {
				exports++
				if s.name == "Bindings" {
					err := gfError(s.line, "exported name %q is reserved for host bindings", s.name)
					return nil, gfWrapDiagnosticError("gflow.validate", err)
				}
			}
			if err := gfLibraryStatements(s.body); err != nil {
				return nil, gfWrapDiagnosticError("gflow.validate", err)
			}
		}
		if exports == 0 {
			err := errors.New("gflow library requires at least one exported function")
			return nil, gfWrapDiagnosticError("gflow.validate", err)
		}
	}
	checked, err := gfCheck(body, goPackages, moduleFunctions, moduleRecords)
	if err != nil {
		return nil, gfWrapDiagnosticError("gflow.check", err)
	}
	return checked, nil
}

func compileGFlow(source, packageName string, library bool) (string, error) {
	return compileGFlowWithOptions(source, packageName, library, GFlowOptions{})
}

func compileGFlowWithOptions(source, packageName string, library bool, options GFlowOptions) (string, error) {
	checked, err := analyzeGFlowWithOptions(source, library, options)
	if err != nil {
		return "", err
	}
	g := &gfGenerator{}
	if library {
		g.libraryRuntime(packageName, checked)
	} else {
		g.out.WriteString(gfRuntimeSource)
	}
	g.recordTypes(checked, library)
	for _, f := range checked.ordered {
		fmt.Fprintf(&g.out, "\nfunc %s(gfState *gfRuntime", f.goName)
		for _, b := range f.params {
			fmt.Fprintf(&g.out, ", %s %s", b.goName, gfTypeName(b.typ))
		}
		g.out.WriteString(")")
		if f.returns {
			g.out.WriteString(" " + gfTypeName(f.result))
		}
		g.out.WriteString(" {\ngfState.enter(" + strconv.Itoa(f.result.line) + ")\ndefer gfState.leave()\n")
		if f.host {
			g.hostFunction(f)
			g.out.WriteString("}\n")
			continue
		}
		g.declarations(f.scope, len(f.params))
		for _, condition := range f.requires {
			fmt.Fprintf(&g.out, "if !(%s) { gfAbort(%d, \"precondition failed\") }\n",
				g.expression(condition), condition.line)
		}
		g.statements(f.body, f.ensures)
		// The verifier proves all returning paths. Go still requires a final
		// terminator when a return lies inside a syntactically conditional loop.
		if f.returns {
			fmt.Fprintf(&g.out, "gfAbort(%d, \"function ended without a value\")\nreturn %s\n", f.result.line, gfZero(f.result))
		}
		g.out.WriteString("}\n")
	}
	if library {
		for _, f := range checked.ordered {
			if f.exported {
				g.exportFunction(f)
			}
		}
	} else {
		g.out.WriteString("\nfunc runFlow() (gfErr error) {\n")
		g.out.WriteString("defer func() { if v := recover(); v != nil { if e, ok := v.(error); ok { gfErr = e } else { gfErr = fmt.Errorf(\"runtime error: %v\", v) } } }()\n")
		g.out.WriteString("gfState := &gfRuntime{input: bufio.NewReader(os.Stdin)}\n_ = gfState\n")
		g.declarations(checked.main, 0)
		g.statements(checked.program, nil)
		g.out.WriteString("return nil\n}\n")
	}
	generated := g.out.String()
	if len(checked.goPackages) > 0 {
		importBlock := strings.Index(generated, "import (\n")
		if importBlock < 0 {
			return "", gfWrapDiagnosticError("gflow.generate", errors.New("generated Go has no import block"))
		}
		importBlock += len("import (\n")
		var imports strings.Builder
		aliases := make([]string, 0, len(checked.goPackages))
		for alias := range checked.goPackages {
			aliases = append(aliases, alias)
		}
		sort.Strings(aliases)
		for _, alias := range aliases {
			pkg := checked.goPackages[alias]
			fmt.Fprintf(&imports, "%s %q\n", pkg.goName, pkg.path)
		}
		generated = generated[:importBlock] + imports.String() + generated[importBlock:]
	}
	result, err := format.Source([]byte(generated))
	if err != nil {
		return "", gfWrapDiagnosticError("gflow.generate", fmt.Errorf("invalid generated gflow Go: %w", err))
	}
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, "gflow.go", result, 0)
	if err != nil {
		return "", gfWrapDiagnosticError("gflow.generate", fmt.Errorf("invalid generated gflow Go: %w", err))
	}
	gfImportMu.Lock()
	config := types.Config{Importer: gfImports, Sizes: types.SizesFor("gc", "386")}
	_, err = config.Check("gflow", files, []*ast.File{file}, nil)
	gfImportMu.Unlock()
	if err != nil {
		return "", gfWrapDiagnosticError("gflow.generate", fmt.Errorf("invalid generated gflow types: %w", err))
	}
	return string(result), nil
}

func gfLibraryStatements(body []*gfStmt) error {
	for _, s := range body {
		if s.kind == "say" || s.kind == "ask" {
			return gfError(s.line, "library functions cannot use say or ask; use host bindings for I/O")
		}
		if err := gfLibraryStatements(s.body); err != nil {
			return err
		}
		if err := gfLibraryStatements(s.other); err != nil {
			return err
		}
	}
	return nil
}

func (g *gfGenerator) libraryRuntime(packageName string, checked *gfChecker) {
	runtime := strings.Replace(gfRuntimeSource, "package main", "package "+packageName, 1)
	runtime = strings.Replace(runtime, "\"bufio\"", "\"bufio\"\n\"context\"", 1)
	runtime = strings.Replace(runtime, `func main() {
	if err := runFlow(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

`, "", 1)
	runtime = strings.Replace(runtime, "type gfRuntime struct { input *bufio.Reader; steps, depth int }",
		"type gfRuntime struct { input *bufio.Reader; steps, depth int; ctx context.Context; bindings Bindings }", 1)
	runtime = strings.Replace(runtime, "func (s *gfRuntime) step(line int) {\n",
		"func (s *gfRuntime) step(line int) {\nif err := s.ctx.Err(); err != nil { panic(err) }\n", 1)
	g.out.WriteString(runtime)
	g.out.WriteString("\n// Bindings supplies the explicitly declared host functions.\ntype Bindings struct {\n")
	for _, f := range checked.ordered {
		if f.host {
			fmt.Fprintf(&g.out, "%s func(context.Context", f.name)
			for _, b := range f.params {
				fmt.Fprintf(&g.out, ", %s", gfTypeName(b.typ))
			}
			fmt.Fprintf(&g.out, ") (%s, error)\n", gfTypeName(f.result))
		}
	}
	g.out.WriteString("}\n")
}

func (g *gfGenerator) recordTypes(checked *gfChecker, library bool) {
	for _, record := range checked.recordOrder {
		fmt.Fprintf(&g.out, "\ntype %s struct {\n", record.goName)
		for _, field := range record.ordered {
			fmt.Fprintf(&g.out, "%s %s\n", field.goName, gfTypeName(&gfType{mask: field.typ}))
		}
		g.out.WriteString("}\n")
	}
	if !library {
		return
	}
	for _, record := range checked.recordOrder {
		fmt.Fprintf(&g.out, "\nfunc gfValidateRecord%s(line int, value %s) %s {\n", record.goName, record.goName, record.goName)
		hasText := false
		for _, field := range record.ordered {
			if field.typ == gfText {
				hasText = true
				break
			}
		}
		if hasText {
			g.out.WriteString("gfTextBytes := 0\n")
		}
		for _, field := range record.ordered {
			switch field.typ {
			case gfText:
				fmt.Fprintf(&g.out, "if len(value.%s) > (1<<20)-gfTextBytes { gfAbort(line, \"record text exceeds the 1 MiB limit\") }\ngfTextBytes += len(value.%s)\n", field.goName, field.goName)
				fmt.Fprintf(&g.out, "value.%s = gfTextJoin(line, value.%s)\n", field.goName, field.goName)
			case gfFloat:
				fmt.Fprintf(&g.out, "value.%s = gfFinite(line, value.%s)\n", field.goName, field.goName)
			}
		}
		g.out.WriteString("return value\n}\n")
	}
}

func gfLibraryValue(t *gfType, value string, line int) string {
	switch t.mask {
	case gfIntList, gfFloatList, gfTextList, gfBoolList:
		return fmt.Sprintf("gfList(%d, %s)", line, value)
	case gfText:
		return fmt.Sprintf("gfTextJoin(%d, %s)", line, value)
	case gfFloat:
		return fmt.Sprintf("gfFinite(%d, %s)", line, value)
	case gfRecord:
		return fmt.Sprintf("gfValidateRecord%s(%d, %s)", t.record.goName, line, value)
	default:
		return value
	}
}

func (g *gfGenerator) hostFunction(f *gfFunction) {
	line := f.result.line
	fmt.Fprintf(&g.out, "if gfState.bindings.%s == nil { gfAbort(%d, %s) }\n",
		f.name, line, strconv.Quote("missing host binding "+f.name))
	fmt.Fprintf(&g.out, "gfValue, gfErr := gfState.bindings.%s(gfState.ctx", f.name)
	for _, b := range f.params {
		fmt.Fprintf(&g.out, ", %s", gfLibraryValue(b.typ, b.goName, line))
	}
	g.out.WriteString(")\n")
	fmt.Fprintf(&g.out, "if gfErr != nil { panic(fmt.Errorf(%s, gfErr)) }\n",
		strconv.Quote(fmt.Sprintf("line %d: host %s: %%w", line, f.name)))
	g.out.WriteString("if gfErr := gfState.ctx.Err(); gfErr != nil { panic(gfErr) }\n")
	fmt.Fprintf(&g.out, "return %s\n", gfLibraryValue(f.result, "gfValue", line))
}

func (g *gfGenerator) exportFunction(f *gfFunction) {
	fmt.Fprintf(&g.out, "\n// %s invokes the corresponding GFlow function.\nfunc %s(ctx context.Context, bindings Bindings", f.name, f.name)
	for i, b := range f.params {
		fmt.Fprintf(&g.out, ", gfArg%d %s", i, gfTypeName(b.typ))
	}
	fmt.Fprintf(&g.out, ") (gfResult %s, gfErr error) {\n", gfTypeName(f.result))
	g.out.WriteString("if ctx == nil { return gfResult, fmt.Errorf(\"nil context\") }\n")
	g.out.WriteString("defer func() { if v := recover(); v != nil { if e, ok := v.(error); ok { gfErr = e } else { gfErr = fmt.Errorf(\"runtime error: %v\", v) } } }()\n")
	g.out.WriteString("gfState := &gfRuntime{ctx: ctx, bindings: bindings}\n")
	var call strings.Builder
	fmt.Fprintf(&call, "%s(gfState", f.goName)
	for i, b := range f.params {
		fmt.Fprintf(&call, ", %s", gfLibraryValue(b.typ, fmt.Sprintf("gfArg%d", i), f.result.line))
	}
	call.WriteString(")")
	value := call.String()
	value = gfLibraryValue(f.result, value, f.result.line)
	fmt.Fprintf(&g.out, "return %s, nil\n}\n", value)
}

var gfImportMu sync.Mutex
var gfImports = importer.Default()

type gfGenerator struct {
	out  strings.Builder
	next int
}

func gfTypeName(t *gfType) string {
	switch t.mask {
	case gfInt:
		return "int64"
	case gfFloat:
		return "float64"
	case gfText:
		return "string"
	case gfBool:
		return "bool"
	case gfIntList:
		return "[]int64"
	case gfFloatList:
		return "[]float64"
	case gfTextList:
		return "[]string"
	case gfBoolList:
		return "[]bool"
	case gfRecord:
		return t.record.goName
	}
	return ""
}

func gfLanguageTypeName(t *gfType) string {
	switch t.mask {
	case gfVoid:
		return "void"
	case gfInt:
		return "whole"
	case gfFloat:
		return "decimal"
	case gfText:
		return "text"
	case gfBool:
		return "boolean"
	case gfIntList:
		return "list of whole"
	case gfFloatList:
		return "list of decimal"
	case gfTextList:
		return "list of text"
	case gfBoolList:
		return "list of boolean"
	case gfRecord:
		return t.record.name
	}
	return ""
}

func gfZero(t *gfType) string {
	switch t.mask {
	case gfIntList, gfFloatList, gfTextList, gfBoolList:
		return "nil"
	case gfText:
		return `""`
	case gfBool:
		return "false"
	case gfRecord:
		return t.record.goName + "{}"
	}
	return "0"
}
func (g *gfGenerator) declarations(scope *gfScope, skip int) {
	for _, b := range scope.bindings[skip:] {
		fmt.Fprintf(&g.out, "var %s %s\n_ = %s\n", b.goName, gfTypeName(b.typ), b.goName)
	}
	for _, b := range scope.bindings[:skip] {
		fmt.Fprintf(&g.out, "_ = %s\n", b.goName)
	}
}
func (g *gfGenerator) statements(body []*gfStmt, ensures []*gfExpr) {
	for _, s := range body {
		line := strconv.Itoa(s.line)
		switch s.kind {
		case "flow", "define", "record":
		case "let", "var", "const", "set", "increase", "decrease":
			fmt.Fprintf(&g.out, "%s = %s\n", s.binding.goName, g.expression(s.exprs[0]))
		case "say":
			var args []string
			for _, e := range s.exprs {
				args = append(args, g.expression(e))
			}
			fmt.Fprintf(&g.out, "gfSay(%s, %s)\n", line, strings.Join(args, ", "))
		case "ask":
			fmt.Fprintf(&g.out, "%s = gfState.ask(%s, gfTextJoin(%s, %s))\n", s.binding.goName, line, line, g.expression(s.exprs[0]))
		case "expect":
			fmt.Fprintf(&g.out, "if !(%s) { gfAbort(%s, \"expectation failed\") }\n", g.expression(s.exprs[0]), line)
		case "call":
			g.out.WriteString(g.expression(s.exprs[0]) + "\n")
		case "return":
			if len(ensures) == 0 {
				g.out.WriteString("return " + g.expression(s.exprs[0]) + "\n")
				break
			}
			g.out.WriteString("gfContractResult := " + g.expression(s.exprs[0]) + "\n")
			for _, condition := range ensures {
				fmt.Fprintf(&g.out, "if !(%s) { gfAbort(%d, \"postcondition failed\") }\n",
					g.expression(condition), condition.line)
			}
			g.out.WriteString("return gfContractResult\n")
		case "stop":
			g.out.WriteString("break\n")
		case "skip":
			g.out.WriteString("continue\n")
		case "if":
			fmt.Fprintf(&g.out, "if %s {\n", g.expression(s.exprs[0]))
			g.statements(s.body, ensures)
			if len(s.other) > 0 {
				g.out.WriteString("} else {\n")
				g.statements(s.other, ensures)
			}
			g.out.WriteString("}\n")
		case "repeat":
			if s.name == "count" || s.name == "auto" && s.exprs[0].typ.mask == gfInt {
				id := g.next
				g.next++
				fmt.Fprintf(&g.out, "for gfN%d, gfI%d := gfCount(%s, %s), int64(0); gfI%d < gfN%d; gfI%d++ {\n",
					id, id, line, g.expression(s.exprs[0]), id, id, id)
			} else {
				cond := g.expression(s.exprs[0])
				if s.name == "until" {
					cond = "!(" + cond + ")"
				}
				fmt.Fprintf(&g.out, "for %s {\n", cond)
			}
			fmt.Fprintf(&g.out, "gfState.step(%s)\n", line)
			g.statements(s.body, ensures)
			g.out.WriteString("}\n")
		}
	}
}
func (g *gfGenerator) expression(e *gfExpr) string {
	line := strconv.Itoa(e.line)
	args := make([]string, len(e.args))
	for i, a := range e.args {
		args[i] = g.expression(a)
	}
	switch e.op {
	case "number":
		return gfTypeName(e.typ) + "(" + e.value + ")"
	case "text":
		return strconv.Quote(e.value)
	case "bool":
		return e.value
	case "list":
		var literal strings.Builder
		listType := gfTypeName(e.typ)
		fmt.Fprintf(&literal, "func() %s { var gfBuilder gfListBuilder[%s];", listType, strings.TrimPrefix(listType, "[]"))
		for _, arg := range args {
			fmt.Fprintf(&literal, "gfBuilder.add(%s, %s);", line, arg)
		}
		literal.WriteString("return gfBuilder.values }()")
		return literal.String()
	case "index":
		return "gfIndex(" + line + ", " + args[0] + ", " + args[1] + ")"
	case "field":
		return args[0] + "." + e.field.goName
	case "construct":
		var fields []string
		for i, name := range e.names {
			fields = append(fields, e.typ.record.fields[name].goName+": "+args[i])
		}
		return e.typ.record.goName + "{" + strings.Join(fields, ", ") + "}"
	case "name":
		return e.binding.goName
	case "call":
		return e.function.goName + "(gfState" + gfArgumentSuffix(args) + ")"
	case "goCall":
		call := e.goFunc.pkg.goName + "." + e.goFunc.name + "(" + strings.Join(args, ", ") + ")"
		return gfLibraryValue(e.typ, call, e.line)
	case "interpolate":
		return "gfTextJoin(" + line + gfArgumentSuffix(args) + ")"
	case "join":
		return "gfTextJoin(" + line + gfArgumentSuffix(args) + ")"
	case "unary!":
		return "(!" + args[0] + ")"
	case "unary+":
		return args[0]
	case "unary-":
		if e.typ.mask == gfInt {
			return "gfNeg(" + line + ", " + args[0] + ")"
		}
		return "gfFinite(" + line + ", -" + args[0] + ")"
	case "even":
		return "(" + args[0] + " % int64(2) == 0)"
	case "odd":
		return "(" + args[0] + " % int64(2) != 0)"
	case "empty":
		return "(" + args[0] + ` == "")`
	case "&&", "||":
		return "(" + args[0] + " " + e.op + " " + args[1] + ")"
	case "+", "-", "*", "/", "%":
		if e.typ.mask == gfText {
			return "gfTextJoin(" + line + gfArgumentSuffix(args) + ")"
		}
		if e.typ.mask == gfInt {
			name := map[string]string{"+": "gfAdd", "-": "gfSub", "*": "gfMul", "%": "gfMod"}[e.op]
			return name + "(" + line + gfArgumentSuffix(args) + ")"
		}
		if e.op == "/" && e.args[0].typ.mask == gfInt && e.args[1].typ.mask == gfInt {
			return "gfWholeDiv(" + line + gfArgumentSuffix(args) + ")"
		}
		for i, a := range e.args {
			if a.typ.mask == gfInt {
				args[i] = "float64(" + args[i] + ")"
			}
		}
		if e.op == "/" {
			return "gfDiv(" + line + gfArgumentSuffix(args) + ")"
		}
		if e.op == "%" {
			return "gfFloatMod(" + line + gfArgumentSuffix(args) + ")"
		}
		return "gfFinite(" + line + ", (" + args[0] + " " + e.op + " " + args[1] + "))"
	case "==", "!=", "<", ">", "<=", ">=":
		if e.args[0].typ.mask&gfNumeric != 0 && e.args[1].typ.mask&gfNumeric != 0 && e.args[0].typ.mask != e.args[1].typ.mask {
			for i, a := range e.args {
				if a.typ.mask == gfInt {
					args[i] = "float64(" + args[i] + ")"
				}
			}
		}
		return "(" + args[0] + " " + e.op + " " + args[1] + ")"
	}
	return ""
}
func gfArgumentSuffix(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return ", " + strings.Join(args, ", ")
}

const gfRuntimeSource = `package main

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
)

func main() {
	if err := runFlow(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type gfRuntimeError struct { line int; message string }
func (e gfRuntimeError) Error() string { return fmt.Sprintf("line %d: %s", e.line, e.message) }
func gfAbort(line int, message string) { panic(gfRuntimeError{line, message}) }

type gfRuntime struct { input *bufio.Reader; steps, depth int }
func (s *gfRuntime) enter(line int) {
	s.depth++
	if s.depth > 512 { gfAbort(line, "function recursion exceeds the 512 call limit") }
	s.step(line)
}
func (s *gfRuntime) leave() { s.depth-- }
func (s *gfRuntime) step(line int) {
	s.steps++
	if s.steps > 1000000 { gfAbort(line, "execution exceeds the 1000000 loop/call step limit") }
}
func (s *gfRuntime) ask(line int, prompt string) string {
	if _, err := fmt.Fprint(os.Stdout, prompt, " "); err != nil { gfAbort(line, "write prompt: "+err.Error()) }
	var value strings.Builder
	for {
		part, err := s.input.ReadSlice('\n')
		if value.Len()+len(part) > 1<<20 { gfAbort(line, "input exceeds the 1 MiB text limit") }
		value.Write(part)
		if err == bufio.ErrBufferFull { continue }
		if err != nil && (err != io.EOF || value.Len() == 0) { gfAbort(line, "read input: "+err.Error()) }
		break
	}
	return strings.TrimSuffix(strings.TrimSuffix(value.String(), "\n"), "\r")
}
func gfSay(line int, values ...any) {
	if _, err := fmt.Fprintln(os.Stdout, values...); err != nil { gfAbort(line, "write output: "+err.Error()) }
}
func gfTextJoin(line int, values ...any) string {
	var out strings.Builder
	for _, value := range values {
		part := fmt.Sprint(value)
		if out.Len()+len(part) > 1<<20 { gfAbort(line, "text exceeds the 1 MiB limit") }
		out.WriteString(part)
	}
	return out.String()
}
type gfListBuilder[T any] struct { values []T; textBytes int }
func (b *gfListBuilder[T]) add(line int, value T) {
	if len(b.values) >= 65536 { gfAbort(line, "list exceeds the 65536 element limit") }
	switch v := any(value).(type) {
	case string:
		if len(v) > (1<<20)-b.textBytes { gfAbort(line, "list text exceeds the 1 MiB limit") }
		b.textBytes += len(v)
	case float64:
		gfFinite(line, v)
	}
	b.values = append(b.values, value)
}
func gfList[T any](line int, values []T) []T {
	if len(values) > 65536 { gfAbort(line, "list exceeds the 65536 element limit") }
	builder := gfListBuilder[T]{values: make([]T, 0, len(values))}
	for _, value := range values { builder.add(line, value) }
	return builder.values
}
func gfIndex[T any](line int, values []T, index int64) T {
	if index < 0 || index >= int64(len(values)) { gfAbort(line, "list index out of bounds") }
	return values[index]
}
func gfCount(line int, n int64) int64 {
	if n < 0 { gfAbort(line, "repeat count cannot be negative") }
	return n
}
func gfAdd(line int, a, b int64) int64 {
	if b > 0 && a > math.MaxInt64-b || b < 0 && a < math.MinInt64-b { gfAbort(line, "whole-number overflow") }
	return a+b
}
func gfSub(line int, a, b int64) int64 {
	if b > 0 && a < math.MinInt64+b || b < 0 && a > math.MaxInt64+b { gfAbort(line, "whole-number overflow") }
	return a-b
}
func gfMul(line int, a, b int64) int64 {
	if a != 0 && b != 0 {
		if a == math.MinInt64 && b == -1 || b == math.MinInt64 && a == -1 { gfAbort(line, "whole-number overflow") }
		value := a*b
		if value/b != a { gfAbort(line, "whole-number overflow") }
		return value
	}
	return 0
}
func gfNeg(line int, a int64) int64 {
	if a == math.MinInt64 { gfAbort(line, "whole-number overflow") }
	return -a
}
func gfMod(line int, a, b int64) int64 {
	if b == 0 { gfAbort(line, "division by zero") }
	r := a%b
	if r != 0 && (r < 0) != (b < 0) { r += b }
	return r
}
func gfFinite(line int, n float64) float64 {
	if math.IsNaN(n) || math.IsInf(n, 0) { gfAbort(line, "decimal arithmetic is outside the float64 range") }
	return n
}
func gfDiv(line int, a, b float64) float64 {
	if b == 0 { gfAbort(line, "division by zero") }
	return gfFinite(line, a/b)
}
func gfWholeDiv(line int, a, b int64) float64 {
	if b == 0 { gfAbort(line, "division by zero") }
	if a == math.MinInt64 && b == -1 { gfAbort(line, "whole-number overflow") }
	if a%b == 0 {
		q := a/b
		n := float64(q)
		if n >= 9223372036854775808.0 || int64(n) != q {
			gfAbort(line, "exact whole quotient cannot be represented as float64 in this milestone")
		}
		return n
	}
	return gfFinite(line, float64(a)/float64(b))
}
func gfFloatMod(line int, a, b float64) float64 {
	if b == 0 { gfAbort(line, "division by zero") }
	return gfFinite(line, math.Mod(a,b))
}
`
