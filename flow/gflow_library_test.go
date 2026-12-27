package flow

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestGFlowLibraryGoIntegration(t *testing.T) {
	example, err := os.ReadFile(filepath.Join("..", "examples", "library", "greeting.gflow"))
	if err != nil {
		t.Fatal(err)
	}
	source := string(example) + `
export define Divide(value: whole) returns decimal
  return 10 / value
end
export define IsEven(value: whole) returns boolean
  return value is even
end
export define Decimal(value: decimal) returns decimal
  return value
end
export define Positive(value: whole) returns whole
  requires value > 0
  ensures result > 0
  return value
end
host Change(values: list of whole) returns list of whole
export define KeepOriginal(values: list of whole) returns whole
  let changed be Change(values)
  return values[0]
end
export define Echo(values: list of whole) returns list of whole
  ensures result[0] is values[0]
  return values
end
export define HostResult(values: list of whole) returns list of whole
  return Change(values)
end
export define Decimals(values: list of decimal) returns list of decimal
  return values
end
export define Texts(values: list of text) returns list of text
  return values
end
export define Flags(values: list of boolean) returns list of boolean
  return values
end
export define Empty() returns list of whole
  return []
end
`
	generated, err := CompileGFlowLibrary(source, "greeting")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":                                 "module example.com/host\n\ngo 1.22\n",
		filepath.Join("greeting", "greeting.go"): generated,
		"host_test.go": `package host_test
import (
    "context"
    "errors"
    "math"
    "strings"
    "testing"
    "example.com/host/greeting"
)
func TestIntegration(t *testing.T) {
    ctx := context.Background()
    b := greeting.Bindings{
        Upper: func(ctx context.Context, s string) (string, error) { return strings.ToUpper(s), nil },
        AddTax: func(ctx context.Context, n float64) (float64, error) { return n * 1.1, nil },
    }
    got, err := greeting.Greet(ctx, b, "Ada")
    if err != nil || got != "Hello, ADA" { t.Fatalf("%q %v", got, err) }
    if got, err := greeting.Total(ctx, b, 20); err != nil || math.Abs(got-22) > 1e-9 { t.Fatalf("total: %v %v", got, err) }
    if _, err := greeting.Total(ctx, b, -1); err == nil || !strings.Contains(err.Error(), "expectation failed") { t.Fatalf("expectation: %v", err) }
    if got, err := greeting.IsEven(ctx, b, 4); err != nil || !got { t.Fatalf("boolean: %v %v", got, err) }
    if got, err := greeting.Positive(ctx, b, 4); err != nil || got != 4 { t.Fatalf("contract: %v %v", got, err) }
    if _, err := greeting.Positive(ctx, b, -1); err == nil || !strings.Contains(err.Error(), "precondition failed") { t.Fatalf("precondition: %v", err) }
    b.Change = func(_ context.Context, values []int64) ([]int64, error) { values[0] = 99; return values, nil }
    input := []int64{7, 8}
    if got, err := greeting.KeepOriginal(ctx, b, input); err != nil || got != 7 || input[0] != 7 { t.Fatalf("host alias: %v %v %v", got, err, input) }
    output, err := greeting.Echo(ctx, b, input)
    if err != nil || len(output) != 2 || output[0] != 7 { t.Fatalf("echo: %v %v", output, err) }
    output[0] = 10
    if input[0] != 7 { t.Fatalf("output aliases input: %v", input) }
    if out, err := greeting.Empty(ctx, b); err != nil || len(out) != 0 { t.Fatalf("empty: %v %v", out, err) }
    if out, err := greeting.Flags(ctx, b, []bool{true}); err != nil || !out[0] { t.Fatalf("flags: %v %v", out, err) }
    if _, err := greeting.Echo(ctx, b, make([]int64, 65536)); err != nil { t.Fatalf("list size boundary: %v", err) }
    if _, err := greeting.Echo(ctx, b, make([]int64, 65537)); err == nil || !strings.Contains(err.Error(), "element limit") { t.Fatalf("list size: %v", err) }
    if _, err := greeting.Decimals(ctx, b, []float64{math.Inf(1)}); err == nil { t.Fatal("accepted infinite list item") }
    if _, err := greeting.Texts(ctx, b, []string{strings.Repeat("x", 1<<20), "a"}); err == nil || !strings.Contains(err.Error(), "list text exceeds") { t.Fatalf("list text limit: %v", err) }
    retained := []int64{12}
    b.Change = func(_ context.Context, values []int64) ([]int64, error) { return retained, nil }
    hostOutput, err := greeting.HostResult(ctx, b, input)
    if err != nil { t.Fatalf("host result: %v", err) }
    retained[0] = 77
    if hostOutput[0] != 12 { t.Fatalf("host output alias: %v", hostOutput) }
    b.Change = func(_ context.Context, values []int64) ([]int64, error) { return make([]int64, 65537), nil }
    if _, err := greeting.KeepOriginal(ctx, b, input); err == nil || !strings.Contains(err.Error(), "element limit") { t.Fatalf("host output size: %v", err) }
    if _, err := greeting.Decimal(ctx, b, math.Inf(1)); err == nil { t.Fatal("accepted infinite decimal") }
    if _, err := greeting.Greet(ctx, greeting.Bindings{}, "Ada"); err == nil || !strings.Contains(err.Error(), "missing host binding Upper") { t.Fatalf("missing binding: %v", err) }
    sentinel := errors.New("host failed")
    b.Upper = func(context.Context, string) (string, error) { return "", sentinel }
    if _, err := greeting.Greet(ctx, b, "Ada"); !errors.Is(err, sentinel) { t.Fatalf("host error: %v", err) }
    b.Upper = func(context.Context, string) (string, error) { return strings.Repeat("x", (1<<20)+1), nil }
    if _, err := greeting.Greet(ctx, b, "Ada"); err == nil || !strings.Contains(err.Error(), "text exceeds") { t.Fatalf("host output limit: %v", err) }
    if _, err := greeting.Divide(ctx, b, 0); err == nil || !strings.Contains(err.Error(), "division by zero") { t.Fatalf("runtime error: %v", err) }
    cancelled, cancel := context.WithCancel(ctx)
    cancel()
    if _, err := greeting.Greet(cancelled, b, "Ada"); !errors.Is(err, context.Canceled) { t.Fatalf("cancelled: %v", err) }
    active, cancel := context.WithCancel(ctx)
    b.Upper = func(context.Context, string) (string, error) { cancel(); return "ADA", nil }
    if _, err := greeting.Greet(active, b, "Ada"); !errors.Is(err, context.Canceled) { t.Fatalf("host cancellation: %v", err) }
    if _, err := greeting.Greet(nil, b, "Ada"); err == nil { t.Fatal("accepted nil context") }
    if _, err := greeting.Greet(ctx, b, strings.Repeat("x", (1<<20)+1)); err == nil { t.Fatal("accepted oversized text") }
}
`,
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "test", "./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generated Go integration: %v\n%s", err, output)
	}
}

func TestGFlowRecordLibraryInterop(t *testing.T) {
	source := `record Person
  name: text
  age: whole
  score: decimal
  note: text
  active: boolean
end
host Change(person: Person) returns Person
export define Echo(person: Person) returns Person
  ensures result.name is person.name
  return person
end
export define ThroughHost(person: Person) returns Person
  return Change(person)
end
`
	generated, err := CompileGFlowLibrary(source, "records")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":                               "module example.com/records\n\ngo 1.22\n",
		filepath.Join("records", "records.go"): generated,
		"host_test.go": `package host_test
import (
    "context"
    "math"
    "strings"
    "testing"
    "example.com/records/records"
)
func TestRecordInterop(t *testing.T) {
    ctx := context.Background()
    bindings := records.Bindings{
        Change: func(_ context.Context, value records.Person) (records.Person, error) {
            value.Name = "host:" + value.Name
            value.Score += 1
            return value, nil
        },
    }
    input := records.Person{Name: "Ada", Age: 37, Score: 2.5, Note: "memo", Active: true}
    got, err := records.Echo(ctx, bindings, input)
    if err != nil || got != input { t.Fatalf("echo: %#v %v", got, err) }
    got, err = records.ThroughHost(ctx, bindings, input)
    if err != nil || got.Name != "host:Ada" || got.Score != 3.5 || input.Name != "Ada" { t.Fatalf("host copy: %#v %v %#v", got, err, input) }
    oversized := input
    oversized.Name = strings.Repeat("x", (1<<20)+1)
    if _, err := records.Echo(ctx, bindings, oversized); err == nil || !strings.Contains(err.Error(), "text exceeds") { t.Fatalf("oversized input: %v", err) }
    combined := input
    combined.Name = strings.Repeat("n", 1<<19)
    combined.Note = strings.Repeat("d", (1<<19)+1)
    if _, err := records.Echo(ctx, bindings, combined); err == nil || !strings.Contains(err.Error(), "record text exceeds") { t.Fatalf("combined record text: %v", err) }
    bindings.Change = func(_ context.Context, value records.Person) (records.Person, error) {
        value.Score = math.Inf(1)
        return value, nil
    }
    if _, err := records.ThroughHost(ctx, bindings, input); err == nil || !strings.Contains(err.Error(), "decimal arithmetic") { t.Fatalf("infinite host output: %v", err) }
}
`,
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "test", "./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generated record library integration: %v\n%s", err, output)
	}
}

func TestGFlowLibraryValidation(t *testing.T) {
	cases := []struct{ source, packageName, message string }{
		{"export define F(x: text) returns text\nreturn x\nend", "main", "package name"},
		{"export define f(x: text) returns text\nreturn x\nend", "greeting", "uppercase"},
		{"export define Bindings() returns text\nreturn \"x\"\nend", "greeting", "reserved"},
		{"host Upper(x: text) returns text", "greeting", "at least one exported"},
		{"export define F(x: number) returns text\nreturn \"x\"\nend", "greeting", "unknown record type"},
		{"export define F(x: text) returns whole\nreturn x\nend", "greeting", "incompatible types"},
		{"host Upper(x: text) returns text\nexport define F() returns text\nreturn Upper(1)\nend", "greeting", "incompatible types"},
		{"export define F() returns text\nsay \"x\"\nreturn \"x\"\nend", "greeting", "cannot use say"},
		{"export define F() returns text\nask \"?\" into x\nreturn x\nend", "greeting", "cannot use"},
		{"say 1\nexport define F() returns text\nreturn \"x\"\nend", "greeting", "top level"},
		{"export define F() returns text\nlet x be 1\nend", "greeting", "every path"},
	}
	for _, tc := range cases {
		t.Run(tc.message+"/"+tc.source, func(t *testing.T) {
			_, err := CompileGFlowLibrary(tc.source, tc.packageName)
			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("expected %q, got %v", tc.message, err)
			}
		})
	}
}

func TestInspectGFlowLibrary(t *testing.T) {
	source := `host Upper(value: text) returns text
host Transform(values: list of decimal) returns list of boolean
export define Greet(name: text, count: whole) returns text
  return Upper(name)
end
define Internal()
  let initialized be true
end`
	signatures, err := InspectGFlowLibrary(source)
	if err != nil {
		t.Fatal(err)
	}
	want := []GFlowSignature{
		{
			Name: "Upper", Parameters: []GFlowParameter{{Name: "value", Type: "text"}},
			Result: "text", Host: true,
		},
		{
			Name: "Transform", Parameters: []GFlowParameter{{Name: "values", Type: "list of decimal"}},
			Result: "list of boolean", Host: true,
		},
		{
			Name: "Greet", Parameters: []GFlowParameter{
				{Name: "name", Type: "text"}, {Name: "count", Type: "whole"},
			},
			Result: "text", Exported: true,
		},
		{Name: "Internal", Result: "void"},
	}
	if !reflect.DeepEqual(signatures, want) {
		t.Fatalf("signatures = %#v, want %#v", signatures, want)
	}
	encoded, err := json.Marshal(signatures[0])
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(encoded), `{"name":"Upper","parameters":[{"name":"value","type":"text"}],"result":"text","exported":false,"host":true}`; got != want {
		t.Fatalf("JSON signature = %s, want %s", got, want)
	}

	if _, err := InspectGFlowLibrary(`export define F(x: text) returns whole
  return x
end`); err == nil || !strings.Contains(err.Error(), "incompatible types") {
		t.Fatalf("accepted invalid signature: %v", err)
	}
}
