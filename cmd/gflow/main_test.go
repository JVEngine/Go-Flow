package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/JVEngine/Go-Flow/ai"
)

func TestCompileCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := command(context.Background(), []string{"compile", "-"}, strings.NewReader("say 42"), &stdout, &stderr)
	if err != nil || !strings.Contains(stdout.String(), "fmt.Println(42)") {
		t.Fatal(stdout.String(), stderr.String(), err)
	}
}

func TestCompileLibrary(t *testing.T) {
	source := "export define Greet(name: text) returns text\nreturn name\nend"
	var stdout, stderr bytes.Buffer
	err := command(context.Background(), []string{"compile", "-language", "gflow", "-package", "greeting", "-"}, strings.NewReader(source), &stdout, &stderr)
	if err != nil || !strings.Contains(stdout.String(), "package greeting") || !strings.Contains(stdout.String(), "func Greet(") {
		t.Fatal(stdout.String(), stderr.String(), err)
	}
	for _, args := range [][]string{
		{"compile", "-package", "greeting", "-"},
		{"compile", "-language", "gflow", "-package", "greeting", "-allow-go", "-"},
		{"check", "-package", "greeting", "-"},
		{"generate", "-package", "greeting"},
	} {
		if err := command(context.Background(), args, strings.NewReader(source), &stdout, &stderr); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

func TestCommandErrors(t *testing.T) {
	for _, args := range [][]string{
		{"invalid"}, {"compile"}, {"compile", "-", "-"},
		{"compile", "-timeout", "0", "-"}, {"build", "-"},
		{"run", "-o", "unexpected", "-"}, {"check", "-o", "unexpected", "-"},
	} {
		var stdout, stderr bytes.Buffer
		if err := command(context.Background(), args, strings.NewReader("say 1"), &stdout, &stderr); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

func TestCheckAndRun(t *testing.T) {
	for _, action := range []string{"check", "run"} {
		t.Run(action, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			err := command(context.Background(), []string{action, "-"}, strings.NewReader("let total be 6 * 7\nexpect total == 42\nsay total"), &stdout, &stderr)
			if err != nil {
				t.Fatal(stderr.String(), err)
			}
			want := "42\n"
			if action == "check" {
				want = "Flow is valid.\n"
			}
			if stdout.String() != want {
				t.Fatalf("got %q, want %q", stdout.String(), want)
			}
		})
	}
}

func TestFailedExpectation(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := command(context.Background(), []string{"run", "-"}, strings.NewReader("expect 1 == 2\nsay \"unreachable\""), &stdout, &stderr)
	if err == nil || stdout.Len() != 0 || !strings.Contains(stderr.String(), "expectation failed at line 1") {
		t.Fatal(stdout.String(), stderr.String(), err)
	}
	if strings.Contains(stderr.String(), "panic") || strings.Contains(stderr.String(), "main.go") {
		t.Fatal("assertion failure should not include a stack trace", stderr.String())
	}
}

func TestBuildCommand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app")
	var stdout, stderr bytes.Buffer
	err := command(context.Background(), []string{"build", "-o", path, "-"}, strings.NewReader("say 1"), &stdout, &stderr)
	if err != nil {
		t.Fatal(stderr.String(), err)
	}
	if info, err := os.Stat(path); err != nil || info.Size() == 0 {
		t.Fatal(info, err)
	}
}

func TestOutputNeverOverwrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "source.flow")
	if err := os.WriteFile(path, []byte("say 1"), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if err := command(context.Background(), []string{"compile", "-o", path, path}, nil, &stdout, &stderr); err == nil {
		t.Fatal("overwrote input")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "say 1" {
		t.Fatal(string(data), err)
	}
}

func TestReadLimit(t *testing.T) {
	if _, err := readLimited(strings.NewReader(strings.Repeat("a", (1<<20)+1))); err == nil {
		t.Fatal("accepted oversized input")
	}
}

func TestInputCancellation(t *testing.T) {
	reader, writer := io.Pipe()
	defer writer.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := readLimitedContext(ctx, reader); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("blocked input must respect timeout", err)
	}
	if _, err := writer.Write([]byte("say 1")); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal("cancellation did not close the reader", err)
	}
}

func TestGenerateFallbackOptions(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := command(context.Background(), []string{"generate", "-prompt", "make a total"}, strings.NewReader(""), &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "-endpoint") || !strings.Contains(err.Error(), "-llm-cli") {
		t.Fatal("generate without an LLM must list external and other-LLM options", err)
	}
}

func TestGenerationDisabled(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := command(context.Background(), []string{"generate", "-ai=false"}, nil, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "AI generation is disabled") || stdout.Len() != 0 {
		t.Fatal(stdout.String(), stderr.String(), err)
	}
}

func TestGFlowLanguageSelection(t *testing.T) {
	source := "var answer = 42\nif answer == 42\nsay answer\nelse\nsay 0\nend"
	for _, input := range []string{"program.gflow", "program.jflow", "-"} {
		t.Run(input, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			args := []string{"run"}
			path := input
			if input == "-" {
				args = append(args, "-language", "gflow")
			} else {
				path = filepath.Join(t.TempDir(), input)
				if err := os.WriteFile(path, []byte(source), 0600); err != nil {
					t.Fatal(err)
				}
			}
			args = append(args, path)
			if err := command(context.Background(), args, strings.NewReader(source), &stdout, &stderr); err != nil {
				t.Fatal(stderr.String(), err)
			}
			if stdout.String() != "42\n" {
				t.Fatalf("got %q", stdout.String())
			}
		})
	}
}

func TestGFlowSourceModuleCLI(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "main.gflow")
	modulePath := filepath.Join(dir, "math.gflow")
	if err := os.WriteFile(mainPath, []byte(`use "./math.gflow" as math
say math.AddOne(41)
`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(modulePath, []byte(`export define AddOne(value: whole) returns whole
return value + 1
end
`), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if err := command(context.Background(), []string{"run", mainPath}, nil, &stdout, &stderr); err != nil {
		t.Fatal(stderr.String(), err)
	}
	if stdout.String() != "42\n" {
		t.Fatalf("got %q", stdout.String())
	}
}

func TestGFlowSourceModuleCLIPathBoundary(t *testing.T) {
	root := t.TempDir()
	outsideDir := t.TempDir()
	mainPath := filepath.Join(root, "main.gflow")
	importPath := "../" + filepath.Base(outsideDir) + "/outside.gflow"
	source := `use "` + importPath + `" as external
say external.Value()
`
	if err := os.WriteFile(mainPath, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outsideDir, "outside.gflow"), []byte(`export define Value() returns whole
return 1
end
`), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	err := command(context.Background(), []string{"check", mainPath}, nil, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "must remain inside the source directory") {
		t.Fatalf("module import escaped the source directory: %v", err)
	}
}

func TestGFlowGoPackageCLI(t *testing.T) {
	var stdout, stderr bytes.Buffer
	source := `use go "strings" as textutil
say textutil.ToUpper("hello")
`
	if err := command(context.Background(), []string{"run", "-language", "gflow", "-go-package", "strings", "-"},
		strings.NewReader(source), &stdout, &stderr); err != nil {
		t.Fatal(stderr.String(), err)
	}
	if stdout.String() != "HELLO\n" {
		t.Fatalf("got %q", stdout.String())
	}
	if err := command(context.Background(), []string{"check", "-go-package", "strings", "-"},
		strings.NewReader("say 1"), &stdout, &stderr); err == nil || !strings.Contains(err.Error(), "requires the readable gflow") {
		t.Fatalf("legacy flow accepted Go package allowlist: %v", err)
	}
}

func TestGFlowBuildDefaultOutput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "program.gflow")
	if err := os.WriteFile(path, []byte("say 42"), 0600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	args := []string{"build", path}
	if err := command(context.Background(), args, nil, &stdout, &stderr); err != nil {
		t.Fatal(stderr.String(), err)
	}
	output := strings.TrimSuffix(path, ".gflow")
	if runtime.GOOS == "windows" {
		output += ".exe"
	}
	if info, err := os.Stat(output); err != nil || info.Size() == 0 {
		t.Fatal(info, err)
	}
	if err := command(context.Background(), args, nil, &stdout, &stderr); err == nil {
		t.Fatal("overwrote default build output")
	}
}

func TestGenerateCanonicalValidation(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		valid        bool
	}{
		{"compatible", "say 42", true},
		{"legacy only", "say uint64(18446744073709551615)", false},
		{"native", "use \"os\"\nsay 42", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"choices": []any{map[string]any{
						"message": map[string]string{"content": tc.source},
					}},
				})
			}))
			defer server.Close()
			path := filepath.Join(t.TempDir(), "generated.gflow")
			var stdout, stderr bytes.Buffer
			args := []string{"generate", "-endpoint", server.URL, "-model", "test",
				"-prompt", "test request", "-o", path}
			err := command(context.Background(), args, nil, &stdout, &stderr)
			if !tc.valid {
				if err == nil {
					t.Fatal("accepted incompatible or native generated source")
				}
				if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatal("wrote rejected source", statErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := command(context.Background(), []string{"run", path}, nil, &stdout, &stderr); err != nil {
				t.Fatal(stderr.String(), err)
			}
			if stdout.String() != "42\n" {
				t.Fatal(stdout.String())
			}
		})
	}
}

func TestGenerateReadableGFlow(t *testing.T) {
	source := "var answer = 40\nincrease answer by 2\nsay answer"
	for _, tc := range []struct {
		name string
		args []string
		run  []string
	}{
		{
			name: "selected by extension",
			args: []string{"-o", filepath.Join(t.TempDir(), "generated.gflow")},
		},
		{
			name: "selected explicitly",
			args: []string{"-language", "gflow", "-o", filepath.Join(t.TempDir(), "generated.flow")},
			run:  []string{"-language", "gflow"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Messages []struct {
						Role    string `json:"role"`
						Content string `json:"content"`
					} `json:"messages"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				if len(body.Messages) != 2 || body.Messages[0].Role != "system" ||
					body.Messages[0].Content != ai.GFlowSystemInstruction ||
					body.Messages[1].Content != "generate a mutable total" {
					t.Errorf("unexpected generation instructions: %+v", body.Messages)
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"choices": []any{map[string]any{
						"message":       map[string]string{"content": source},
						"finish_reason": "stop",
					}},
				})
			}))
			defer server.Close()
			path := tc.args[len(tc.args)-1]
			args := append([]string{"generate", "-endpoint", server.URL, "-model", "test",
				"-prompt", "generate a mutable total"}, tc.args...)
			var stdout, stderr bytes.Buffer
			if err := command(context.Background(), args, nil, &stdout, &stderr); err != nil {
				t.Fatal(stderr.String(), err)
			}
			runArgs := append([]string{"run"}, tc.run...)
			runArgs = append(runArgs, path)
			if err := command(context.Background(), runArgs, nil, &stdout, &stderr); err != nil {
				t.Fatal(stderr.String(), err)
			}
			if stdout.String() != "42\n" {
				t.Fatalf("got %q", stdout.String())
			}
		})
	}
}

func TestGenerateLegacyFlowRemainsDefault(t *testing.T) {
	source := `say uint64(18446744073709551615)`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		if len(body.Messages) != 2 || body.Messages[0].Content != ai.SystemInstruction {
			t.Errorf("legacy generation used different instructions: %+v", body.Messages)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
			"message": map[string]string{"content": source},
		}}})
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "generated.flow")
	var stdout, stderr bytes.Buffer
	args := []string{"generate", "-endpoint", server.URL, "-model", "test",
		"-prompt", "generate a wide integer", "-o", path}
	if err := command(context.Background(), args, nil, &stdout, &stderr); err != nil {
		t.Fatal(stderr.String(), err)
	}
	if err := command(context.Background(), []string{"run", path}, nil, &stdout, &stderr); err != nil {
		t.Fatal(stderr.String(), err)
	}
	if stdout.String() != "18446744073709551615\n" {
		t.Fatalf("got %q", stdout.String())
	}
}
