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

func TestGFlowLibraryValidation(t *testing.T) {
	cases := []struct{ source, packageName, message string }{
		{"export define F(x: text) returns text\nreturn x\nend", "main", "package name"},
		{"export define f(x: text) returns text\nreturn x\nend", "greeting", "uppercase"},
		{"export define Bindings() returns text\nreturn \"x\"\nend", "greeting", "reserved"},
		{"host Upper(x: text) returns text", "greeting", "at least one exported"},
		{"export define F(x: number) returns text\nreturn \"x\"\nend", "greeting", "scalar type"},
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
