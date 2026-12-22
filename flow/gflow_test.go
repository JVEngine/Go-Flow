package flow

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

var gfTestSequence atomic.Uint64

// Keep generated programs inside the checkout and remove them after each test.
func gfBuildTestProgram(t *testing.T, source string) string {
	t.Helper()
	generated, err := CompileGFlow(source)
	if err != nil {
		t.Fatal(err)
	}
	dir := ".gflow-test-" + strconv.Itoa(os.Getpid()) + "-" + strconv.FormatUint(gfTestSequence.Add(1), 10)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	path := filepath.Join(dir, "main.go")
	if err := os.WriteFile(path, []byte(generated), 0600); err != nil {
		t.Fatal(err)
	}
	binary, err := filepath.Abs(filepath.Join(dir, "program.exe"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-o", binary, path)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build generated program: %v\n%s", err, output)
	}
	return binary
}

func TestGFlowReadableProgram(t *testing.T) {
	source := `flow "Readable"
define fib(n)
  if n is less than 2 then return n
  return fib(n minus 1) plus fib(n minus 2)
end
func area with width and height
  return width times height
end
define greet with name
  say "Hello, {name}!"
end
ask "Name: " into name
call greet with name
const limit = 6
var total = 0
let n be equal to 0
for n is less than limit
  increase n by 1
  if n is even then continue
  set total to total plus n
  if n is at least 5 then break
end
decrease total by 1
repeat 2 times
  increase total by 1
end
repeat until total is 12
  total = total + 1
end
if yes and not no
  let visible be "visible"
else
  visible = "unreachable"
end
if total is greater than 20
  say "bad"
otherwise if total is greater than or equal to 12
  say visible, area(3, 4), call fib with 10, 7 divided by 2, 8 / 2
otherwise
  say "bad"
end
for 2 times
  say "Ready"
end
expect total equals 12
assert (-3 modulo 2) is 1
say "\{literal}", -(-1), "text" joined with true, "score:" plus 12
`
	first, err := CompileGFlow(source)
	if err != nil {
		t.Fatal(err)
	}
	second, err := CompileGFlow(source)
	if err != nil || first != second {
		t.Fatal("readable compilation is not deterministic", err)
	}
	binary := gfBuildTestProgram(t, source)
	cmd := exec.Command(binary)
	cmd.Stdin = strings.NewReader("Ada Lovelace\r\n")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run readable program: %v\n%s", err, output)
	}
	want := "Name:  Hello, Ada Lovelace!\nvisible 12 55 3.5 4\nReady\nReady\n{literal} 1 texttrue score:12\n"
	if string(output) != want {
		t.Fatalf("output:\n%s\nwant:\n%s", output, want)
	}
}

func TestGFlowAskPromptSpacing(t *testing.T) {
	binary := gfBuildTestProgram(t, `ask "What is your name?" into name
say "Hello,", name
`)
	cmd := exec.Command(binary)
	cmd.Stdin = strings.NewReader("Ada\n")
	output, err := cmd.CombinedOutput()
	if err != nil || string(output) != "What is your name? Hello, Ada\n" {
		t.Fatalf("ask prompt spacing: %v\n%s", err, output)
	}
}

func TestGFlowVerification(t *testing.T) {
	cases := []struct{ source, message string }{
		{"say missing", "unknown binding"},
		{"say x\nlet x be 1", "unknown binding"},
		{"if yes\nlet x be 1\nend\nsay x", "may not be initialized"},
		{"repeat 1 times\nlet x be 1\nend\nsay x", "may not be initialized"},
		{"let x be 1\nif yes\nlet x be 2\nend", "duplicate name"},
		{"if yes\nlet x be 1\nelse\nlet x be 2\nend", "duplicate name"},
		{"const x = 1\nset x to 2", "immutable"},
		{"const x = \"a\"\nask \"?\" into x", "immutable"},
		{"let x be 1\nset x to \"text\"", "incompatible types"},
		{"ask \"?\" into x\nsay x + 1\nif x\nsay 1\nend", "incompatible types"},
		{"if 1\nsay 2\nend", "incompatible types"},
		{"repeat 1.5 times\nsay 1\nend", "incompatible types"},
		{"return 1", "return outside"},
		{"stop", "outside a loop"},
		{"skip", "outside a loop"},
		{"define f(x)\nreturn x\nend\nsay f()", "expects 1"},
		{"define f(x)\nreturn x\nend\nsay f(1), f(\"a\")", "incompatible types"},
		{"define f(x)\nif x is 1 then return x\nend\nsay f(1)", "every path"},
		{"define f(x)\nreturn f(x)\nend\nsay f(1)", "cannot infer"},
		{"define f(x)\nreturn x\nend", "cannot infer"},
		{"define f()\ndefine g()\nsay 1\nend\nend\nf()", "only allowed at program level"},
		{"let global be 1\ndefine f()\nreturn global\nend\nsay f()", "do not capture"},
		{"let x be 9223372036854775808\nsay x", "int64 range"},
		{"say -9223372036854775809", "int64 range"},
		{"say 1e999", "float64 range"},
		{"say 1__2", "invalid number"},
		{"say fmt.Println(1)", "expected a scalar"},
		{"say int64(1)", "expected a scalar"},
		{"use \"os\"\nsay 1", "expected a scalar"},
		{"go\nfunc evil()\nend\nend\nsay 1", "expected a scalar"},
		{"say func() int { return 1 }()", "unsupported character"},
		{"let _private be 1", "reserved name"},
		{"let main be 1", "reserved name"},
		{"let gfState be 1", "reserved name"},
		{"define switch()\nreturn 1\nend\nsay switch()", "reserved name"},
		{"say 1; panic(1)", "unsupported character"},
		{"say [1,2]", "unsupported character"},
		{"if true\nsay 1", "expected \"end\""},
	}
	for _, tc := range cases {
		t.Run(tc.source, func(t *testing.T) {
			_, err := CompileGFlow(tc.source)
			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("wanted %q, got %v", tc.message, err)
			}
		})
	}
}

func TestCompileGFlowWithDiagnostics(t *testing.T) {
	source := "say \"é\"\r\nsay \"é\", missing"
	_, diagnostics, err := CompileGFlowWithDiagnostics(source)
	if err == nil || len(diagnostics) != 1 {
		t.Fatalf("expected one diagnostic, got %#v, %v", diagnostics, err)
	}
	diagnostic := diagnostics[0]
	if diagnostic.Code != "gflow.check" ||
		diagnostic.Message != `unknown binding "missing" (functions do not capture program bindings)` {
		t.Fatalf("unexpected diagnostic: %#v", diagnostic)
	}
	wantStart := strings.Index(source, "say \"é\", missing")
	if diagnostic.Range == nil || *diagnostic.Range != (GFlowSourceRange{
		Start: wantStart, End: len(source), StartLine: 2, StartColumn: 1, EndLine: 2, EndColumn: 17,
	}) {
		t.Fatalf("unexpected source range: %#v", diagnostic.Range)
	}
	if err.Error() != "line 2: unknown binding \"missing\" (functions do not capture program bindings)" {
		t.Fatalf("CompileGFlow error compatibility changed: %v", err)
	}
	encoded, err := json.Marshal(diagnostic)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"code":"gflow.check"`) ||
		!strings.Contains(string(encoded), `"startLine":2`) {
		t.Fatalf("diagnostic JSON is missing structured fields: %s", encoded)
	}

	if _, diagnostics, err := CompileGFlowWithDiagnostics("say 42"); err != nil || len(diagnostics) != 0 {
		t.Fatalf("valid source returned diagnostics: %#v, %v", diagnostics, err)
	}
	for _, tc := range []struct {
		source, code string
	}{
		{"say @", "gflow.lex"},
		{"if true\nsay 1", "gflow.parse"},
		{"# no executable statements", "gflow.validate"},
	} {
		_, diagnostics, err := CompileGFlowWithDiagnostics(tc.source)
		if err == nil || len(diagnostics) != 1 || diagnostics[0].Code != tc.code {
			t.Errorf("%q: got %#v, %v; want %s", tc.source, diagnostics, err, tc.code)
		}
	}
}

func TestGFlowRuntimeFailures(t *testing.T) {
	binary := gfBuildTestProgram(t, `define failure(mode)
if mode is "add" then return 9223372036854775807 plus 1
if mode is "subtract" then return -9223372036854775808 minus 1
if mode is "multiply" then return -9223372036854775808 times -1
if mode is "negate"
  let smallest be -9223372036854775808
  return -smallest
end
if mode is "divide"
  say 1 divided by 0
  return 0
end
if mode is "divide-overflow"
  say -9223372036854775808 divided by -1
  return 0
end
if mode is "divide-precision"
  say 9223372036854775807 divided by 1
  return 0
end
if mode is "modulo" then return 1 modulo 0
if mode is "recursive" then return failure(mode)
if mode is "loop"
  repeat while yes
  end
end
return 0
end
ask "" into mode
if mode is "input" then ask "" into another
say failure(mode)
`)
	for _, mode := range []string{"add", "subtract", "multiply", "negate", "divide", "divide-overflow", "divide-precision", "modulo", "recursive", "loop", "input", ""} {
		t.Run(mode, func(t *testing.T) {
			cmd := exec.Command(binary)
			if mode != "" {
				cmd.Stdin = strings.NewReader(mode + "\n")
			}
			output, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(output), "line ") || strings.Contains(string(output), "panic:") || strings.Contains(string(output), "goroutine") {
				t.Fatalf("expected clean propagated runtime error, got %v\n%s", err, output)
			}
			if mode == "add" || mode == "subtract" || mode == "multiply" || mode == "negate" || mode == "divide-overflow" {
				if !strings.Contains(string(output), "overflow") {
					t.Fatalf("expected whole-number overflow: %s", output)
				}
				if mode == "divide-precision" && !strings.Contains(string(output), "cannot be represented") {
					t.Fatalf("expected explicit division precision limitation: %s", output)
				}
			}
		})
	}
}

func TestGFlowBoundariesAndBudgets(t *testing.T) {
	binary := gfBuildTestProgram(t, `let largest be 9223372036854775807
let smallest be -9223372036854775808
say largest, smallest, largest minus 1 plus 1, smallest times 1, 3.5 plus 1
`)
	output, err := exec.Command(binary).CombinedOutput()
	if err != nil || string(output) != "9223372036854775807 -9223372036854775808 9223372036854775807 -9223372036854775808 4.5\n" {
		t.Fatalf("numeric boundaries: %v\n%s", err, output)
	}
	for _, source := range []string{
		strings.Repeat("#\n", (1<<19)+1),
		"say " + strings.Repeat("(", 200) + "1" + strings.Repeat(")", 200),
		"say \"" + strings.Repeat("a", 4097) + "\"",
		strings.Repeat("if true\n", 150) + "say 1\n" + strings.Repeat("end\n", 150),
	} {
		if _, err := CompileGFlow(source); err == nil {
			t.Fatal("accepted source exceeding a size/complexity budget")
		}
	}
}

func TestGFlowInlineAndBlockAliases(t *testing.T) {
	for _, source := range []string{
		"IF yes THEN say 1 OTHERWISE say 2.",
		"REPEAT 2 TIMES DO\nSAY 1\nEND REPEAT",
		"if false then say 1\notherwise if true then say 2\notherwise say 3",
		"if false\nsay 1\nelse if true then say 2\nend",
		"define f with a and b\nif a > b\nreturn a\nelse\nreturn b\nend\nend\nsay f(1,2)",
		"define twice(x)\nreturn x times 2\nend\nsay twice(1.5)",
		"define even(n)\nif n is 0 then return yes\nreturn odd(n minus 1)\nend\ndefine odd(n)\nif n is 0 then return no\nreturn even(n minus 1)\nend\nsay even(10)",
		"let n = 0\nwhile n < 2\nincrease n by 1\nend while\nsay n",
		"let text be \"\"\nrepeat until text is \"quit\"\nask \"?\" into text\nend repeat",
	} {
		if _, err := CompileGFlow(source); err != nil {
			t.Errorf("%s: %v", source, err)
		}
	}
}
