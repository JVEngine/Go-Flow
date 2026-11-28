package flow

import (
	"fmt"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

func TestCompile(t *testing.T) {
	source := `flow "Shopping"
let price be 12
set quantity to 3
let total be price * quantity
expect total == 36
say "Total:"
print total
assert len("hello") == 5
`
	got, err := Compile(source)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Compile(source)
	if err != nil || got != again {
		t.Fatal("compilation is not deterministic", err)
	}
	for _, want := range []string{"const total = price * quantity", "fmt.Println(total)", "if !(total == 36)"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "generated.go", got, parser.AllErrors); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidFlows(t *testing.T) {
	for _, source := range []string{
		"", `flow "empty"`, `flow "x"
flow "y"
say 1`, `let x be 1
let x be 2`, "let _ be 1", "let true be 1", "let int be 1", "say missing",
		"expect 1", `let x be "a" + 1`, "say 1 / 0", "say 2147483648",
		"let x be 1\nlet y be x()\nsay y", "say os.Exit(0)",
		"say func() int { return 1 }()", "say <-channel", "say &true",
		"say []int{1}", "say string", "say len(1)", "say len(\"a\", \"b\")",
		"say nil", "say 1; panic(1)", "let x be x + 1",
		"go\nfunc evil() {}\nend go\nsay 1", "use \"os\"\nsay 1",
		"make me a website", "let x to 1", "set x be 1", "say",
	} {
		t.Run(source, func(t *testing.T) {
			if _, err := Compile(source); err == nil {
				t.Fatalf("accepted invalid flow: %q", source)
			}
		})
	}
}

func TestWhitespaceAndConstants(t *testing.T) {
	for _, source := range []string{
		"# comment\n// comment\n  let  x\t be  2\nsay x",
		`let unused be "ok"
say "a  be  b"`,
		"say int64(9223372036854775807)",
		"say uint64(18446744073709551615)",
		"say float64(1) / 2",
		"expect true && !false",
	} {
		if _, err := Compile(source); err != nil {
			t.Errorf("%q: %v", source, err)
		}
	}
}

func TestNativeGo(t *testing.T) {
	source := `flow "Native"
use "strings"
go
func greeting(name string) string {
	return strings.ToUpper("hello " + name)
}
end go
let message be greeting("world")
say message
expect message == "HELLO WORLD"
`
	if _, err := Compile(source); err == nil {
		t.Fatal("native Go accepted without permission")
	}
	got, err := CompileWithOptions(source, Options{AllowGo: true})
	if err != nil || !strings.Contains(got, `message := greeting("world")`) {
		t.Fatal(got, err)
	}
	for _, bad := range []string{
		"go\nfunc hello() {}\nsay 1",
		"go\npackage evil\nend go\nsay 1",
		"go\nfunc init() {}\nend go\nsay 1",
		"use \"fmt\"\nsay 1",
		"use \"os\"\nuse \"os\"\nsay 1",
		"use os\nsay 1",
	} {
		if _, err := CompileWithOptions(bad, Options{AllowGo: true}); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestParseRepresentation(t *testing.T) {
	p, err := Parse("flow \"Name\"\nlet x be 1\nsay x", Options{})
	if err != nil {
		t.Fatal(err)
	}

	if p.Name != "Name" || len(p.Statements) != 2 || p.Statements[0].Line != 2 ||
		p.Statements[0].Name != "x" || p.Statements[1].Kind != "say" {
		t.Fatalf("unexpected IR: %+v", p)
	}
}

func TestSourceLimit(t *testing.T) {
	if _, err := Compile(strings.Repeat("#\n", (1<<19)+1)); err == nil {
		t.Fatal("accepted oversized source")
	}
}

func TestConstantExpansionLimit(t *testing.T) {
	source := "let s0 be \"x\"\n"
	for i := 1; i <= 30; i++ {
		source += fmt.Sprintf("let s%d be s%d + s%d\n", i, i-1, i-1)
	}
	source += "say len(s30)"
	if _, err := Compile(source); err == nil || !strings.Contains(err.Error(), "budget") {
		t.Fatal("exponential string expansion must be rejected before type checking", err)
	}
	source = "say " + strings.Repeat("(", 300) + "1" + strings.Repeat(")", 300)
	if _, err := Compile(source); err == nil || !strings.Contains(err.Error(), "complexity") {
		t.Fatal("deep expressions must be rejected", err)
	}
}

func TestConstAlias(t *testing.T) {
	got, err := Compile("const price be 12\nsay price")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "const price = 12") {
		t.Fatalf("const was not compiled as a Go constant:\n%s", got)
	}
	if _, err := Compile("const price to 12\nsay price"); err == nil {
		t.Fatal("const accepted the wrong keyword")
	}
}
