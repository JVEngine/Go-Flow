// Package flow compiles a small, human-readable language to Go.
// Compilation never runs user code or calls an AI provider.
package flow

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"strconv"
	"strings"
)

// Options enables trusted native Go. Native Go is not sandboxed or guaranteed
// deterministic; use the default options for untrusted and AI-generated flows.
type Options struct {
	AllowGo bool
}

// Statement is an immutable binding, output, or assertion.
type Statement struct {
	Line       int
	Kind       string
	Name       string
	Expression string
}

// Program is the declarative representation of a flow.
type Program struct {
	Name       string
	Statements []Statement
	Imports    []string
	NativeGo   string
}

// Parse reads a flow without executing it. A flow header is optional.
func Parse(source string, options Options) (*Program, error) {
	if len(source) > 1024*1024 {
		return nil, fmt.Errorf("flow exceeds the 1 MiB source limit")
	}
	p := &Program{Name: "flow"}
	scanner := bufio.NewScanner(strings.NewReader(source))
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	line := 0
	header := false
	inGo := false
	var native strings.Builder
	names := map[string]bool{}
	stringSizes := map[string]int{}
	expansionBudget := 1 << 20
	nodeBudget := 10000
	for scanner.Scan() {
		line++
		text := strings.TrimSpace(scanner.Text())
		if inGo {
			if text == "end go" {
				inGo = false
			} else {
				native.WriteString(scanner.Text() + "\n")
			}
			continue
		}
		if text == "" || strings.HasPrefix(text, "#") || strings.HasPrefix(text, "//") {
			continue
		}
		fail := func(message string) (*Program, error) {
			return nil, fmt.Errorf("line %d: %s", line, message)
		}
		if text == "go" || strings.HasPrefix(text, "use ") {
			if !options.AllowGo {
				return fail("native Go requires explicit permission")
			}
			if text == "go" {
				inGo = true
				continue
			}
			path := strings.TrimSpace(strings.TrimPrefix(text, "use "))
			value, err := strconv.Unquote(path)
			if err != nil || value == "" || !strings.HasPrefix(path, `"`) {
				return fail(`use requires a quoted Go import path`)
			}
			if value == "fmt" {
				return fail("fmt is already provided by Go-Flow")
			}
			for _, existing := range p.Imports {
				if existing == path {
					return fail("duplicate import")
				}
			}
			p.Imports = append(p.Imports, path)
			continue
		}
		if strings.HasPrefix(text, "flow ") {
			if header || len(p.Statements) > 0 || native.Len() > 0 || len(p.Imports) > 0 {
				return fail("flow header must appear once, before statements")
			}
			name, err := strconv.Unquote(strings.TrimSpace(strings.TrimPrefix(text, "flow ")))
			if err != nil || name == "" {
				return fail(`flow requires a nonempty quoted name`)
			}
			p.Name, header = name, true
			continue
		}
		s := Statement{Line: line}
		switch {
		case strings.HasPrefix(text, "let "), strings.HasPrefix(text, "const "), strings.HasPrefix(text, "set "):
			parts := strings.Fields(text)
			if len(parts) < 4 || ((parts[0] == "let" || parts[0] == "const") && parts[2] != "be") ||
				(parts[0] == "set" && parts[2] != "to") {
				return fail("use 'let name be expression', 'const name be expression', or 'set name to expression'")
			}
			s.Kind, s.Name = "let", parts[1]
			if !token.IsIdentifier(s.Name) || s.Name == "_" || reserved(s.Name) || names[s.Name] {
				return fail("binding name is invalid, reserved, or already defined")
			}
			// Fields accepts tabs and repeated spaces without changing string literals.
			rest := strings.TrimSpace(strings.TrimPrefix(text, parts[0]))
			rest = strings.TrimSpace(strings.TrimPrefix(rest, s.Name))
			s.Expression = strings.TrimSpace(strings.TrimPrefix(rest, parts[2]))
		case strings.HasPrefix(text, "say "), strings.HasPrefix(text, "print "):
			s.Kind = "say"
			s.Expression = strings.TrimSpace(text[strings.IndexByte(text, ' ')+1:])
		case strings.HasPrefix(text, "expect "), strings.HasPrefix(text, "assert "):
			s.Kind = "expect"
			s.Expression = strings.TrimSpace(text[strings.IndexByte(text, ' ')+1:])
		default:
			return fail("unknown statement; use flow, let, say, or expect")
		}
		if !options.AllowGo && len(s.Expression) > 4096 {
			return fail("pure expression exceeds the 4 KiB limit")
		}
		expr, err := parser.ParseExpr(s.Expression)
		if err != nil {
			return fail("invalid Go expression: " + err.Error())
		}
		if !options.AllowGo {
			size, err := expressionSize(expr, stringSizes, &nodeBudget, &expansionBudget, 0)
			if err != nil {
				return fail(err.Error())
			}
			if err := pureExpression(expr, names); err != nil {
				return fail(err.Error())
			}
			if s.Kind == "let" {
				stringSizes[s.Name] = size
			}
		}
		if s.Kind == "let" {
			names[s.Name] = true
		}
		p.Statements = append(p.Statements, s)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read flow: %w", err)
	}
	if inGo {
		return nil, fmt.Errorf("line %d: missing 'end go'", line)
	}
	if len(p.Statements) == 0 {
		return nil, fmt.Errorf("flow must contain at least one statement")
	}
	p.NativeGo = native.String()
	return p, nil
}

func reserved(name string) bool {
	switch name {
	case "true", "false", "nil", "len", "int64", "uint64", "float64", "string", "bool",
		"fmt", "main", "init", "goFlowOutput", "goFlowOS":
		return true
	}
	return types.Universe.Lookup(name) != nil
}

func pureExpression(expr ast.Expr, names map[string]bool) error {
	switch e := expr.(type) {
	case *ast.BasicLit:
		return nil
	case *ast.Ident:
		if names[e.Name] || e.Name == "true" || e.Name == "false" {
			return nil
		}

		return fmt.Errorf("undefined binding %q", e.Name)
	case *ast.ParenExpr:
		return pureExpression(e.X, names)
	case *ast.UnaryExpr:
		if e.Op != token.ADD && e.Op != token.SUB && e.Op != token.NOT && e.Op != token.XOR {
			return fmt.Errorf("operator %s is not allowed in a pure flow", e.Op)
		}
		return pureExpression(e.X, names)
	case *ast.BinaryExpr:
		if err := pureExpression(e.X, names); err != nil {
			return err
		}
		return pureExpression(e.Y, names)
	case *ast.CallExpr:
		f, ok := e.Fun.(*ast.Ident)
		if !ok || e.Ellipsis.IsValid() || len(e.Args) != 1 {
			return fmt.Errorf("only len and scalar conversions are allowed in a pure flow")
		}
		switch f.Name {
		case "len", "int64", "uint64", "float64", "string", "bool":
			return pureExpression(e.Args[0], names)
		}
	}
	return fmt.Errorf("expression is not allowed in a pure flow")
}

// Bound string expansion without materializing constants. Go's type checker
// otherwise expands even tiny exponentially growing concatenation programs.
func expressionSize(expr ast.Expr, sizes map[string]int, nodes, budget *int, depth int) (int, error) {
	*nodes--
	if *nodes < 0 || depth > 256 {
		return 0, fmt.Errorf("flow expression complexity exceeds the budget")
	}
	size := 0
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			value, err := strconv.Unquote(e.Value)
			if err != nil {
				return 0, err
			}
			size = len(value)
		}
	case *ast.Ident:
		size = sizes[e.Name]
	case *ast.ParenExpr:
		return expressionSize(e.X, sizes, nodes, budget, depth+1)
	case *ast.UnaryExpr:
		return expressionSize(e.X, sizes, nodes, budget, depth+1)
	case *ast.BinaryExpr:
		left, err := expressionSize(e.X, sizes, nodes, budget, depth+1)
		if err != nil {
			return 0, err
		}
		right, err := expressionSize(e.Y, sizes, nodes, budget, depth+1)
		if err != nil {
			return 0, err
		}
		if e.Op == token.ADD {
			size = left + right
		}
	case *ast.CallExpr:
		for _, arg := range e.Args {
			argSize, err := expressionSize(arg, sizes, nodes, budget, depth+1)
			if err != nil {
				return 0, err
			}
			if fn, ok := e.Fun.(*ast.Ident); ok && fn.Name == "string" {
				size = argSize + 4 // An integer-to-string conversion needs at most four bytes.
			}
		}
	}
	*budget -= size
	if *budget < 0 {
		return 0, fmt.Errorf("expanded constants exceed the 1 MiB budget")
	}
	return size, nil
}

// Compile validates and generates formatted Go source for an untrusted flow.
func Compile(source string) (string, error) {
	return CompileWithOptions(source, Options{})
}

// CompileWithOptions generates Go source. Pure flows are type-checked here.
// Native flows are syntax-checked; their imports and types must additionally be
// checked by the Go toolchain (the CLI's check/build commands do this).
func CompileWithOptions(source string, options Options) (string, error) {
	p, err := Parse(source, options)
	if err != nil {
		return "", err
	}
	if !options.AllowGo {
		checkSource := "package main\nfunc goFlowOutput(v any) {}\nfunc main() {\n" + body(p, false, true) + "}\n"
		files := token.NewFileSet()
		file, err := parser.ParseFile(files, "flow.go", checkSource, 0)
		if err != nil {
			return "", err
		}
		// Fixed sizes make validation independent of the compiler host. Explicit
		// int64/uint64 conversions keep large outputs portable to 32-bit targets.
		config := types.Config{Sizes: types.SizesFor("gc", "386")}
		if _, err := config.Check("flow", files, []*ast.File{file}, nil); err != nil {
			return "", fmt.Errorf("invalid flow types: %w", err)
		}
	}
	var output strings.Builder
	output.WriteString("package main\n\nimport \"fmt\"\nimport goFlowOS \"os\"\n")
	for _, path := range p.Imports {
		output.WriteString("import " + path + "\n")
	}
	output.WriteString(p.NativeGo)
	output.WriteString("\nfunc main() {\n")
	output.WriteString("if err := runFlow(); err != nil { fmt.Fprintln(goFlowOS.Stderr, err); goFlowOS.Exit(1) }\n}\n\nfunc runFlow() error {\n")
	// Keep fmt used even in a flow consisting only of bindings.
	output.WriteString("_ = fmt.Println\n")
	output.WriteString(body(p, options.AllowGo, false))
	output.WriteString("return nil\n}\n")
	result, err := format.Source([]byte(output.String()))
	if err != nil {
		return "", fmt.Errorf("invalid generated Go: %w", err)
	}
	// A native block is restricted to declarations by its location at package
	// scope. Package/import declarations cannot be smuggled through expressions.
	file, err := parser.ParseFile(token.NewFileSet(), "flow.go", result, 0)
	if err != nil {
		return "", fmt.Errorf("invalid generated Go: %w", err)
	}
	if options.AllowGo {
		for _, d := range file.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil &&
				(fn.Name.Name == "init") {
				return "", fmt.Errorf("native init functions are not supported; use explicit calls")
			}
		}
	}
	return string(result), nil
}

func body(p *Program, native, checking bool) string {
	var out strings.Builder
	for _, s := range p.Statements {
		switch s.Kind {
		case "let":
			if native {
				fmt.Fprintf(&out, "%s := %s\n_ = %s\n", s.Name, s.Expression, s.Name)
			} else {
				fmt.Fprintf(&out, "const %s = %s\n", s.Name, s.Expression)
			}
		case "say":
			if checking {
				fmt.Fprintf(&out, "goFlowOutput(%s)\n", s.Expression)
			} else {
				fmt.Fprintf(&out, "if _, err := fmt.Println(%s); err != nil { return err }\n", s.Expression)
			}
		case "expect":
			if checking {
				fmt.Fprintf(&out, "if !(%s) {}\n", s.Expression)
			} else {
				message := fmt.Sprintf("%s: expectation failed at line %d: %s", p.Name, s.Line, s.Expression)
				fmt.Fprintf(&out, "if !(%s) { return fmt.Errorf(\"%%s\", %s) }\n", s.Expression, strconv.Quote(message))
			}
		}
	}
	return out.String()
}
