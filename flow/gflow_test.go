package flow

import (
	"encoding/json"
	"fmt"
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
		{"define f(x)\nrequires x\nreturn x\nend\nsay f(1)", "incompatible types"},
		{"define positive(x)\nreturn x > 0\nend\ndefine f(x)\nrequires positive(x)\nreturn x\nend\nsay f(1)", "function calls are not allowed in contracts"},
		{"define positive(x)\nreturn x > 0\nend\ndefine f(x)\nensures positive(result)\nreturn x\nend\nsay f(1)", "function calls are not allowed in contracts"},
		{"define f()\nensures result > 0\nsay 1\nend", "returns a value"},
		{"define f(result)\nensures result > 0\nreturn 1\nend\nsay f(1)", "conflicts with the ensures result"},
		{"define f(x)\nensures local > 0\nreturn x\nend\nsay f(1)", "unknown binding"},
		{"define f(x)\nlet local be 1\nensures result > 0\nreturn local\nend\nsay f(1)", "must appear at the start"},
		{"define f(x)\nensures result > 0\nrequires x > 0\nreturn x\nend\nsay f(1)", "must precede ensures"},
		{"define f()\ndefine g()\nsay 1\nend\nend\nf()", "only allowed at program level"},
		{"let global be 1\ndefine f()\nreturn global\nend\nsay f()", "do not capture"},
		{"let x be 9223372036854775808\nsay x", "int64 range"},
		{"say -9223372036854775809", "int64 range"},
		{"say 1e999", "float64 range"},
		{"say 1__2", "invalid number"},
		{"say fmt.Println(1)", "expected a scalar"},
		{"say int64(1)", "expected a scalar"},
		{"use \"os\"\nsay 1", `expected "as"`},
		{"go\nfunc evil()\nend\nend\nsay 1", "expected a scalar"},
		{"say func() int { return 1 }()", "unsupported character"},
		{"let _private be 1", "reserved name"},
		{"let main be 1", "reserved name"},
		{"let gfState be 1", "reserved name"},
		{"define switch()\nreturn 1\nend\nsay switch()", "reserved name"},
		{"say 1; panic(1)", "unsupported character"},
		{"say [1,2]", "incompatible types"},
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

func TestGFlowPeriodSeparatorsRetainSourceKind(t *testing.T) {
	source := "say 1.say 2\nsay 3"
	tokens, err := gfLex(source)
	if err != nil {
		t.Fatal(err)
	}
	var separators []gfToken
	for _, token := range tokens {
		if token.text == "\n" {
			separators = append(separators, token)
		}
	}
	if len(separators) != 2 || separators[0].kind != '.' || separators[0].pos != 5 ||
		separators[1].kind != '\n' || separators[1].line != 1 {
		t.Fatalf("unexpected sentence separators: %#v", separators)
	}
	if _, err := CompileGFlow(source); err != nil {
		t.Fatalf("existing period-separated sentences must still compile: %v", err)
	}
}

func TestGFlowRecordDeclarationParsing(t *testing.T) {
	source := "record Person\n  name: text\n  age: whole\n  score: decimal\n  active: boolean\nend\n"
	tokens, err := gfLex(source)
	if err != nil {
		t.Fatal(err)
	}
	p := &gfParser{tokens: tokens}
	body, err := p.block(true)
	if err != nil {
		t.Fatal(err)
	}
	if len(body) != 1 || body[0].kind != "record" || body[0].name != "Person" {
		t.Fatalf("unexpected declaration: %#v", body)
	}
	want := []gfRecordField{
		{name: "name", typ: gfText, line: 2},
		{name: "age", typ: gfInt, line: 3},
		{name: "score", typ: gfFloat, line: 4},
		{name: "active", typ: gfBool, line: 5},
	}
	fields := body[0].fields
	if len(fields) != len(want) {
		t.Fatalf("got fields %#v, want %#v", fields, want)
	}
	for i := range want {
		if fields[i] != want[i] {
			t.Errorf("field %d: got %#v, want %#v", i, fields[i], want[i])
		}
	}
	librarySource := source + `export define Name(person: Person) returns text
  return "ok"
end
export define Echo(person: Person) returns Person
  return person
end
`
	if _, err := CompileGFlow(source); err != nil {
		t.Errorf("record declarations must compile: %v", err)
	}
	if _, err := CompileGFlowLibrary(librarySource, "records"); err != nil {
		t.Errorf("record signatures must compile in libraries: %v", err)
	}
	signatures, err := InspectGFlowLibrary(librarySource)
	if err != nil {
		t.Fatalf("inspect record declaration and typed signature: %v", err)
	}
	if len(signatures) != 2 || signatures[0].Parameters[0].Type != "Person" || signatures[1].Result != "Person" {
		t.Fatalf("record signature not preserved: %#v", signatures)
	}
}

func TestGFlowRecordDeclarationErrors(t *testing.T) {
	for _, tt := range []struct {
		name, source, want string
	}{
		{"duplicate", "record Person\nname: text\nname: whole\nend", `line 3: duplicate record field "name"`},
		{"missing colon", "record Person\nname text\nend", `expected ":"`},
		{"unknown type", "record Person\nname: Person\nend", "record fields require a scalar type"},
		{"list field", "record Person\nnames: list of text\nend", "record fields require a scalar type"},
		{"missing end", "record Person\nname: text", `expected "end"`},
		{"missing separator", "record Person name: text\nend", "put each sentence on its own line"},
		{"Go field collision", "record Person\nname: text\nName: whole\nend", "map to the same Go field"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := CompileGFlow(tt.source)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got error %v, want %q", err, tt.want)
			}
		})
	}
}

func TestGFlowRecordDeclarationBoundaries(t *testing.T) {
	tokens, err := gfLex("record Person. name: text. end. say 1")
	if err != nil {
		t.Fatal(err)
	}
	p := &gfParser{tokens: tokens}
	body, err := p.block(true)
	if err != nil || len(body) != 2 || len(body[0].fields) != 1 || body[0].fields[0].name != "name" || body[1].kind != "say" {
		t.Fatalf("period-separated declaration: %#v, %v", body, err)
	}
	p = &gfParser{tokens: tokens, nodes: 9999}
	if _, err := p.block(true); err == nil || !strings.Contains(err.Error(), "complexity exceeds the budget") {
		t.Fatalf("record fields must count toward the node budget: %v", err)
	}
	for _, source := range []string{
		"define f()\nrecord Person\nname: text\nend\nend",
		"export define F() returns whole\nrecord Person\nname: text\nend\nreturn 1\nend",
	} {
		var err error
		if strings.HasPrefix(source, "export") {
			_, err = CompileGFlowLibrary(source, "records")
		} else {
			_, err = CompileGFlow(source)
		}
		if err == nil || !strings.Contains(err.Error(), "record declarations are only allowed at program level") {
			t.Errorf("nested record must be rejected: %v", err)
		}
	}
}

func TestGFlowFieldAccessParsing(t *testing.T) {
	for _, source := range []struct {
		input string
		field string
	}{
		{"say person.name", "name"},
		{"say person.name.age", "age"},
		{"say (person).name", ""},
	} {
		t.Run(source.input, func(t *testing.T) {
			tokens, err := gfLex(source.input)
			if err != nil {
				t.Fatal(err)
			}
			p := &gfParser{tokens: tokens}
			statement, err := p.statement()
			if err != nil {
				t.Fatal(err)
			}
			expression := statement.exprs[0]
			if source.field == "" {
				if expression.op == "field" {
					t.Fatalf("field access must require directly adjacent identifiers: %#v", expression)
				}
				return
			}
			if expression.op != "field" || expression.value != source.field {
				t.Fatalf("got expression %#v, want field %q", expression, source.field)
			}
			compileSource := "let person be 1\n" + source.input
			if _, err := CompileGFlow(compileSource); err == nil || !strings.Contains(err.Error(), "no compatible record has field") {
				t.Fatalf("field access on a non-record must be rejected: %v", err)
			}
		})
	}
}

func TestGFlowRecords(t *testing.T) {
	source := `record Person
  name: text
  age: whole
  score: decimal
  active: boolean
end
define makePerson(name, age, score, active)
  return Person(name: name, age: age, score: score, active: active)
end
define checkPerson(person)
  ensures result.name is person.name
  return person
end
let ada be checkPerson(makePerson("Ada", 37, 10.5, true))
say ada.name, ada.age, ada.score, ada.active
`
	binary := gfBuildTestProgram(t, source)
	output, err := exec.Command(binary).CombinedOutput()
	if err != nil {
		t.Fatalf("run record program: %v\n%s", err, output)
	}
	if string(output) != "Ada 37 10.5 true\n" {
		t.Fatalf("output %q", output)
	}
}

func TestGFlowAllowlistedGoPackages(t *testing.T) {
	source := `use go "strings" as textutil
say textutil.ToUpper("hello")
`
	if _, err := CompileGFlow(source); err == nil || !strings.Contains(err.Error(), "not explicitly allowlisted") {
		t.Fatalf("Go imports must require explicit allowlisting: %v", err)
	}
	generated, err := CompileGFlowWithOptions(source, GFlowOptions{GoPackages: []string{"strings"}})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	program := filepath.Join(dir, "main.go")
	if err := os.WriteFile(program, []byte(generated), 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "program.exe")
	if output, err := exec.Command("go", "build", "-o", binary, program).CombinedOutput(); err != nil {
		t.Fatalf("build imported Go package: %v\n%s", err, output)
	}
	output, err := exec.Command(binary).CombinedOutput()
	if err != nil || string(output) != "HELLO\n" {
		t.Fatalf("run imported Go function: %v\n%s", err, output)
	}
}

func TestGFlowAllowlistedGoPackageValidation(t *testing.T) {
	for _, tt := range []struct {
		name, source, want string
	}{
		{"unknown selector", `use go "strings" as s
say s.DoesNotExist("x")`, `has no exported function "DoesNotExist"`},
		{"unsupported scalar type", `use go "strings" as s
say s.Repeat("x", 2)`, "unsupported parameter type"},
		{"Go call in contract", `use go "strings" as s
define hasPrefix(value)
  requires s.HasPrefix(value, "x")
  return true
end`, "function calls are not allowed in contracts"},
		{"missing resolver", `use "./math.gflow" as arithmetic
say 1`, "source module imports require a module resolver"},
		{"mixed constructor args", `use go "strings" as s
say s.ToUpper(value: "x")`, "Go function"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := CompileGFlowWithOptions(tt.source, GFlowOptions{GoPackages: []string{"strings"}})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got error %v, want %q", err, tt.want)
			}
		})
	}
}

func TestGFlowSourceModuleImports(t *testing.T) {
	modules := map[string]string{
		"/project/math.gflow": `export define AddOne(value: whole) returns whole
  return value + 1
end
`,
		"/project/person.gflow": `export record Person
  name: text
  age: whole
end
export define NewPerson(name: text, age: whole) returns Person
  return Person(name: name, age: age)
end
`,
		"/project/wrapper.gflow": `use "./math.gflow" as math
use go "strings" as textutil
export define AddTwo(value: whole) returns whole
  return math.AddOne(value) + 1
end
export define UpperName(value: text) returns text
  return textutil.ToUpper(value)
end
`,
	}
	options := GFlowOptions{
		SourceName: "/project/main.gflow",
		GoPackages: []string{"strings"},
		ResolveModule: func(from, importPath string) (string, string, error) {
			// The resolver receives the importing module's stable identity.
			if from == "/project/wrapper.gflow" {
				importPath = strings.TrimPrefix(importPath, "./")
			} else {
				importPath = strings.TrimPrefix(importPath, "./")
			}
			name := "/project/" + importPath
			source, ok := modules[name]
			if !ok {
				return "", "", fmt.Errorf("unknown module %s", name)
			}
			return name, source, nil
		},
	}
	source := `use "./person.gflow" as people
use "./wrapper.gflow" as arithmetic
use go "strings" as textutil
let person be people.NewPerson("Ada", 37)
say person.name, arithmetic.AddTwo(person.age), arithmetic.UpperName(person.name), textutil.ToLower("Z")
`
	generated, err := CompileGFlowWithOptions(source, options)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	program := filepath.Join(dir, "main.go")
	if err := os.WriteFile(program, []byte(generated), 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "program.exe")
	if output, err := exec.Command("go", "build", "-o", binary, program).CombinedOutput(); err != nil {
		t.Fatalf("build source modules: %v\n%s", err, output)
	}
	output, err := exec.Command(binary).CombinedOutput()
	if err != nil || string(output) != "Ada 39 ADA z\n" {
		t.Fatalf("run source modules: %v\n%s", err, output)
	}
}

func TestGFlowSourceModuleImportErrors(t *testing.T) {
	module := `export define Public() returns whole
  return 1
end
define Hidden()
  return 2
end
`
	resolver := func(from, importPath string) (string, string, error) {
		switch importPath {
		case "./module.gflow":
			return "/project/module.gflow", module, nil
		case "./cycle.gflow":
			return "/project/cycle.gflow", `use "./cycle.gflow" as again
export define F() returns whole
  return 1
end`, nil
		default:
			return "", "", fmt.Errorf("not found")
		}
	}
	for _, tt := range []struct {
		name, source, want string
	}{
		{"private function", `use "./module.gflow" as m
say m.Hidden()`, `does not export function "Hidden"`},
		{"missing resolver", `use "./module.gflow" as m
say 1`, "source module imports require a module resolver"},
		{"cycle", `use "./cycle.gflow" as m
say m.F()`, "source module import cycle"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			options := GFlowOptions{SourceName: "/project/main.gflow", ResolveModule: resolver}
			if tt.name == "missing resolver" {
				options.ResolveModule = nil
			}
			_, err := CompileGFlowWithOptions(tt.source, options)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got error %v, want %q", err, tt.want)
			}
		})
	}
}

func TestGFlowSourceModuleAliasesDoNotLeakAcrossModules(t *testing.T) {
	modules := map[string]string{
		"/project/child.gflow": `use "./inner.gflow" as util
export define Value() returns whole
  return util.Hidden()
end
`,
		"/project/inner.gflow": `export define Visible() returns whole
  return 1
end
define Hidden()
  return 2
end
`,
		"/project/outer.gflow": `export define Hidden() returns whole
  return 3
end
`,
	}
	options := GFlowOptions{
		SourceName: "/project/main.gflow",
		ResolveModule: func(_, importPath string) (string, string, error) {
			name := "/project/" + strings.TrimPrefix(importPath, "./")
			source, ok := modules[name]
			if !ok {
				return "", "", fmt.Errorf("unknown module %s", name)
			}
			return name, source, nil
		},
	}
	source := `use "./child.gflow" as child
use "./outer.gflow" as util
say child.Value()
`
	if _, err := CompileGFlowWithOptions(source, options); err == nil ||
		!strings.Contains(err.Error(), `source module "util" does not export function "Hidden"`) {
		t.Fatalf("outer alias leaked into child module resolution: %v", err)
	}
}

func TestGFlowSourceModuleImportedOnceWithAliases(t *testing.T) {
	module := `export record Item
  value: whole
end
export define CreateItem(value: whole) returns Item
  return Item(value: value)
end
`
	source := `use "./item.gflow" as first
use "./item.gflow" as second
var item be first.CreateItem(1)
set item to second.CreateItem(2)
say item.value
`
	options := GFlowOptions{
		SourceName: "/project/main.gflow",
		ResolveModule: func(_, _ string) (string, string, error) {
			return "/project/item.gflow", module, nil
		},
	}
	generated, err := CompileGFlowWithOptions(source, options)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	program := filepath.Join(dir, "main.go")
	if err := os.WriteFile(program, []byte(generated), 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "program.exe")
	if output, err := exec.Command("go", "build", "-o", binary, program).CombinedOutput(); err != nil {
		t.Fatalf("build duplicate module aliases: %v\n%s", err, output)
	}
	output, err := exec.Command(binary).CombinedOutput()
	if err != nil || string(output) != "2\n" {
		t.Fatalf("run duplicate module aliases: %v\n%s", err, output)
	}
}

func TestGFlowSourceModuleRecordTypeInterop(t *testing.T) {
	module := `export record Person
  name: text
end
`
	source := `use "./person.gflow" as people
export define Echo(person: people.Person) returns people.Person
  return person
end
`
	options := GFlowOptions{
		SourceName: "/project/library.gflow",
		ResolveModule: func(_, _ string) (string, string, error) {
			return "/project/person.gflow", module, nil
		},
	}
	if _, err := CompileGFlowLibraryWithOptions(source, "library", options); err != nil {
		t.Fatal(err)
	}
	signatures, err := InspectGFlowLibraryWithOptions(source, options)
	if err != nil {
		t.Fatal(err)
	}
	if len(signatures) != 1 || signatures[0].Parameters[0].Type != signatures[0].Result {
		t.Fatalf("module record type mismatch in exported signature: %#v", signatures)
	}
}

func TestGFlowRecordValidation(t *testing.T) {
	prefix := `record First
  value: whole
end
record Second
  value: whole
end
`
	for _, tt := range []struct {
		name, source, want string
	}{
		{"unknown record", prefix + "let item be Missing(value: 1)", `unknown record type "Missing"`},
		{"unknown field", prefix + "let item be First(other: 1)", `record "First" has no field "other"`},
		{"missing field", prefix + "let item be First()", `record "First" requires values for all 1 fields`},
		{"duplicate constructor field", prefix + "let item be First(value: 1, value: 2)", `duplicate value for record field "value"`},
		{"positional constructor", prefix + "let item be First(1)", "constructor requires named fields"},
		{"wrong field type", prefix + `let item be First(value: "one")`, "incompatible types"},
		{"unknown access", prefix + "let item be First(value: 1)\nsay item.other", `record "First" has no field "other"`},
		{"nominal mismatch", prefix + "var item be First(value: 1)\nset item to Second(value: 2)", "incompatible types"},
		{"duplicate record", prefix + "record First\nother: text\nend", `duplicate record "First"`},
		{"function name collision", prefix + "define First()\nreturn 1\nend", `function name "First" conflicts with a record`},
		{"record name collision", "record person\nvalue: whole\nend\nsay 1", "record type names must begin"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := CompileGFlow(tt.source)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got error %v, want %q", err, tt.want)
			}
		})
	}
	_, err := CompileGFlowLibrary(prefix+`export define Echo(person: Missing) returns First
  return First(value: 1)
end
`, "records")
	if err == nil || !strings.Contains(err.Error(), `unknown record type "Missing"`) {
		t.Fatalf("unknown typed record must fail: %v", err)
	}
}

func TestGFlowRecordNameRemainsAvailable(t *testing.T) {
	for _, source := range []string{
		"let record be 1\nrecord = 2\nsay record",
		"define record()\n  say 1\nend\nrecord()",
	} {
		if _, err := CompileGFlow(source); err != nil {
			t.Errorf("existing use of record must still compile: %v", err)
		}
	}
}

func TestGFlowContracts(t *testing.T) {
	t.Run("conditions on successful return", func(t *testing.T) {
		binary := gfBuildTestProgram(t, `define positive(value)
requires value > 0
ensures result > 0
return value
end
say positive(4)
`)
		output, err := exec.Command(binary).CombinedOutput()
		if err != nil || string(output) != "4\n" {
			t.Fatalf("got %v\n%s", err, output)
		}
	})

	t.Run("precondition runs before body", func(t *testing.T) {
		binary := gfBuildTestProgram(t, `define positive(value)
requires value > 0
say "body"
return value
end
say positive(0)
`)
		output, err := exec.Command(binary).CombinedOutput()
		if err == nil || !strings.Contains(string(output), "precondition failed") ||
			!strings.Contains(string(output), "line 2") || strings.Contains(string(output), "body") {
			t.Fatalf("precondition did not stop the body: %v\n%s", err, output)
		}
	})

	t.Run("postcondition checks returned value", func(t *testing.T) {
		binary := gfBuildTestProgram(t, `define positive(value)
ensures result > 0
if value > 0 then return value
return -1
end
say positive(1)
say positive(0)
`)
		output, err := exec.Command(binary).CombinedOutput()
		if err == nil || !strings.Contains(string(output), "postcondition failed") ||
			!strings.Contains(string(output), "line 2") || !strings.HasPrefix(string(output), "1\n") {
			t.Fatalf("postcondition did not fail: %v\n%s", err, output)
		}
	})

	t.Run("return expression evaluated once", func(t *testing.T) {
		binary := gfBuildTestProgram(t, `define source()
say "evaluated"
return 1
end
define checked()
ensures result is 1
return source()
end
say checked()
`)
		output, err := exec.Command(binary).CombinedOutput()
		if err != nil || string(output) != "evaluated\n1\n" {
			t.Fatalf("got %v\n%s", err, output)
		}
	})
}

func TestGFlowLists(t *testing.T) {
	binary := gfBuildTestProgram(t, `define first(values)
  ensures result > 0
  return values[0]
end
let values be [10, 20]
let alias be values
set values to [30]
say first(alias), values[0], ["hello", "world"][1], [true][0], [1.5][0]
`)
	output, err := exec.Command(binary).CombinedOutput()
	if err != nil || string(output) != "10 30 world true 1.5\n" {
		t.Fatalf("lists: %v\n%s", err, output)
	}

	for _, source := range []string{
		`let values be [1, "x"]`,
		`let values be [[1]]`,
		`let values be []`,
		`let values be [1]
say values[true]`,
		`let values be [1]
values[0] = 2`,
	} {
		if _, err := CompileGFlow(source); err == nil {
			t.Errorf("accepted invalid list program %q", source)
		}
	}

	binary = gfBuildTestProgram(t, `let values be [1]
ask "" into input
if input is "negative" then say values[-1]
say values[1]`)
	for _, input := range []string{"negative\n", "positive\n"} {
		cmd := exec.Command(binary)
		cmd.Stdin = strings.NewReader(input)
		output, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(output), "list index out of bounds") ||
			strings.Contains(string(output), "panic:") {
			t.Errorf("index %q: %v\n%s", input, err, output)
		}
	}
}

func TestGFlowListTextBudgetStopsEvaluation(t *testing.T) {
	binary := gfBuildTestProgram(t, `define noisy()
say "should not run"
return "later"
end
ask "" into input
let values be [input, input, noisy()]
`)
	cmd := exec.Command(binary)
	cmd.Stdin = strings.NewReader(strings.Repeat("x", (1<<19)+1) + "\n")
	output, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "list text exceeds") ||
		strings.Contains(string(output), "should not run") {
		t.Fatalf("list budget: %v\n%s", err, output)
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
