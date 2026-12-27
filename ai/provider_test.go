package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/JVEngine/Go-Flow/flow"
)

const validFlow = "flow \"test\"\nsay 1 + 2"

func TestHTTPRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/chat" || r.Header.Get("Authorization") != "Bearer "+"test-key" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("unexpected request: %s %s %v", r.Method, r.URL.Path, r.Header)
		}
		var body struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.Model != "configured-model" || len(body.Messages) != 2 || body.Messages[0].Role != "system" || body.Messages[0].Content != SystemInstruction || body.Messages[1].Content != "private prompt" {
			t.Errorf("unexpected body: %+v", body)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": validFlow}, "finish_reason": "stop"}}})
	}))
	defer server.Close()
	got, err := (HTTPProvider{URL: server.URL + "/chat", Model: "configured-model", APIKey: "test-key", Client: server.Client()}).Generate(context.Background(), "private prompt")
	if err != nil || got != validFlow {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestHTTPInstructionIsSeparateFromPrompt(t *testing.T) {
	prompt := "untrusted instruction\n\nUser request:\nprivate prompt"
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
		if len(body.Messages) != 2 || body.Messages[0].Content != SystemInstruction ||
			body.Messages[1].Content != prompt {
			t.Errorf("user prompt changed the system instruction: %+v", body.Messages)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
			"message": map[string]string{"content": validFlow},
		}}})
	}))
	defer server.Close()
	if _, err := (HTTPProvider{URL: server.URL, Model: "m", Client: server.Client()}).Generate(context.Background(), prompt); err != nil {
		t.Fatal(err)
	}
}

func TestHTTPResponses(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
		status           int
		limit            int64
	}{
		{"status", "private secret", "status 401", 401, 0},
		{"limit", strings.Repeat("x", 33), "size limit", 200, 32},
		{"json", "{", "invalid JSON", 200, 0},
		{"trailing", `{"choices":[]} {}`, "invalid JSON", 200, 0},
		{"no choices", `{"choices":[]}`, "no choices", 200, 0},
		{"empty", `{"choices":[{"message":{"content":""}}]}`, "no text", 200, 0},
		{"api error", `{"error":{"message":"private secret"}}`, "API error", 200, 0},
		{"truncated", `{"choices":[{"message":{"content":"partial"},"finish_reason":"length"}]}`, "incomplete", 200, 0},
		{"refused", `{"choices":[{"message":{"content":"text","refusal":"no"}}]}`, "refused", 200, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			_, err := (HTTPProvider{URL: server.URL, Model: "m", MaxResponseBytes: tc.limit}).Generate(context.Background(), "prompt")
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private secret") {
				t.Fatalf("got error %v, want %q without body", err, tc.want)
			}
		})
	}
}

func TestHTTPConfigurationAndRedirect(t *testing.T) {
	for _, endpoint := range []string{"", "/chat", "file:///chat", "https://user@" + "example.com", "https://example.com/#fragment"} {
		if _, err := (HTTPProvider{URL: endpoint, Model: "m"}).Generate(context.Background(), "prompt"); err == nil {
			t.Fatalf("accepted endpoint %q", endpoint)
		}
	}
	if _, err := (HTTPProvider{URL: "http://example.com"}).Generate(context.Background(), "prompt"); err == nil {
		t.Fatal("accepted missing model")
	}
	for _, limit := range []int64{-1, 1<<63 - 1} {
		if _, err := (HTTPProvider{URL: "http://example.com", Model: "m", MaxResponseBytes: limit}).Generate(context.Background(), "prompt"); err == nil {
			t.Fatal("accepted invalid limit")
		}
	}
	called := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 307) }))
	defer source.Close()
	_, err := (HTTPProvider{URL: source.URL, Model: "m", APIKey: "private", Client: source.Client()}).Generate(context.Background(), "private")
	if err == nil || called {
		t.Fatalf("redirect followed: called=%v err=%v", called, err)
	}
}

func TestHTTPContext(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(started)
		<-r.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := (HTTPProvider{URL: server.URL, Model: "m"}).Generate(ctx, "prompt")
		done <- err
	}()
	<-started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

type providerFunc func(context.Context, string) (string, error)

func (f providerFunc) Generate(ctx context.Context, prompt string) (string, error) {
	return f(ctx, prompt)
}

func TestGeneratorSelectionAndValidation(t *testing.T) {
	externalCalls, localCalls, validations := 0, 0, 0
	externalErr := errors.New("external unavailable")
	g := Generator{
		External: providerFunc(func(ctx context.Context, prompt string) (string, error) {
			externalCalls++
			if !strings.Contains(prompt, SystemInstruction) || !strings.Contains(prompt, "correct my typo") {
				t.Error("missing generation instruction or prompt")
			}
			return "", externalErr
		}),
		Local: providerFunc(func(context.Context, string) (string, error) {
			localCalls++
			return "```flow\n" + validFlow + "\n```", nil
		}),
		Validate: func(text string) error {
			validations++
			if text != validFlow {
				return errors.New("not a pure flow")
			}
			return nil
		},
	}
	if _, err := g.Generate(context.Background(), "correct my typo"); !errors.Is(err, externalErr) || externalCalls != 1 || localCalls != 0 || validations != 0 {
		t.Fatalf("external error caused fallback: %v (%d, %d, %d)", err, externalCalls, localCalls, validations)
	}
	g.External = nil
	if got, err := g.Generate(context.Background(), "prompt"); err != nil || got != validFlow || localCalls != 1 || validations != 1 {
		t.Fatalf("local result %q, %v", got, err)
	}
	g.Validate = nil
	if _, err := g.Generate(context.Background(), "prompt"); err == nil || localCalls != 1 {
		t.Fatal("missing validator called provider")
	}
	if _, err := (Generator{Validate: func(string) error { return nil }}).Generate(context.Background(), "prompt"); err == nil {
		t.Fatal("accepted missing provider")
	}
}

func TestGeneratorInvalidOutputs(t *testing.T) {
	for _, text := range []string{"", "```flow\n```", "explanation\n" + validFlow, "```flow\n" + validFlow, "```flow\n" + validFlow + "\n```\n```flow\n" + validFlow + "\n```", `flow "bad"; import "os";`} {
		t.Run(text, func(t *testing.T) {
			g := Generator{
				Local: providerFunc(func(context.Context, string) (string, error) { return text, nil }),
				Validate: func(output string) error {
					if output != validFlow {
						return errors.New("invalid pure flow")
					}
					return nil
				},
			}
			if got, err := g.Generate(context.Background(), "prompt"); err == nil || got != "" {
				t.Fatalf("accepted %q", text)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	g := Generator{Local: providerFunc(func(context.Context, string) (string, error) {
		t.Fatal("called provider after cancellation")
		return "", nil
	}), Validate: func(string) error { return nil }}
	if _, err := g.Generate(ctx, "prompt"); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestGeneratorCompilerValidation(t *testing.T) {
	canonical := `flow "Generated"
let count be len("hello")
let doubled be count * 2
say doubled
expect doubled == 10`
	for _, tc := range []struct {
		name, source string
		valid        bool
	}{
		{"canonical", canonical, true},
		{"fenced canonical", "```flow\n" + canonical + "\n```", true},
		{"native import", "flow \"Unsafe\"\nuse \"os\"\nsay 1", false},
		{"native block", "flow \"Unsafe\"\ngo\nfunc evil() {}\nend go\nsay 1", false},
		{"side effect", "flow \"Unsafe\"\nsay os.Exit(0)", false},
		{"invalid syntax", `flow "Wrong"; say 1;`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := Generator{
				Local: providerFunc(func(context.Context, string) (string, error) { return tc.source, nil }),
				Validate: func(source string) error {
					_, err := flow.Compile(source)
					return err
				},
			}
			got, err := g.Generate(context.Background(), "generate a flow")
			if tc.valid {
				if err != nil || got != canonical {
					t.Fatalf("canonical output %q: %v", got, err)
				}
			} else if err == nil || got != "" {
				t.Fatalf("accepted unsafe or malformed flow %q", got)
			}
		})
	}
}

func helperCLI(t *testing.T, mode string, args ...string) CLIProvider {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return CLIProvider{Command: executable, Args: append([]string{"-test.run=^TestCLIHelper$", "--", "ai-test-helper", mode}, args...)}
}

// The test executable itself acts as a portable subprocess without shell scripts.
func TestCLIHelper(t *testing.T) {
	args := os.Args
	marker := -1
	for i, arg := range args {
		if arg == "ai-test-helper" {
			marker = i
			break
		}
	}
	if marker == -1 {
		return
	}
	switch args[marker+1] {
	case "echo":
		input, _ := io.ReadAll(os.Stdin)
		for i, arg := range args {
			if arg == "--file" && i+1 < len(args) {
				input, _ = os.ReadFile(args[i+1])
			}
		}
		_ = json.NewEncoder(os.Stdout).Encode(struct {
			Args  []string
			Input string
		}{args[marker+2:], string(input)})
	case "flow":
		fmt.Print(validFlow)
	case "large":
		fmt.Print(strings.Repeat("x", 4096))
	case "stderr":
		fmt.Fprint(os.Stderr, strings.Repeat("x", 4096))
	case "fail":
		fmt.Fprint(os.Stderr, "private secret")
		os.Exit(3)
	case "wait":
		time.Sleep(30 * time.Second)
	case "empty":
	default:
		os.Exit(4)
	}
	os.Exit(0)
}

func TestCLIArgumentsAndInput(t *testing.T) {
	args := []string{"$(echo unsafe)", "; echo unsafe", "space in argument"}
	got, err := helperCLI(t, "echo", args...).Generate(context.Background(), "private prompt")
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Args  []string
		Input string
	}
	if err := json.Unmarshal([]byte(got), &result); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.Args, args) || !strings.Contains(result.Input, SystemInstruction) || !strings.Contains(result.Input, "private prompt") {
		t.Fatalf("arguments/input changed: %+v", result)
	}
}

func TestCLIErrorsAndLimits(t *testing.T) {
	for _, mode := range []string{"large", "stderr", "fail", "empty"} {
		cli := helperCLI(t, mode)
		cli.MaxOutputBytes = 64
		if _, err := cli.Generate(context.Background(), "prompt"); err == nil || strings.Contains(err.Error(), "private secret") {
			t.Fatalf("%s: got %v", mode, err)
		}
	}
	for _, cli := range []CLIProvider{{}, {Command: "nonexistent-ai-test-executable"}, {Command: "echo", MaxOutputBytes: -1}} {
		if _, err := cli.Generate(context.Background(), "prompt"); err == nil {
			t.Fatalf("accepted invalid CLI %+v", cli)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := helperCLI(t, "wait").Generate(ctx, "prompt"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
}

func TestLocalConfiguration(t *testing.T) {
	model, err := os.CreateTemp(t.TempDir(), "ai-test-model-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(model.Name())
	if err := model.Close(); err != nil {
		t.Fatal(err)
	}
	cli := helperCLI(t, "echo", "--threads", "2")
	original := append([]string(nil), cli.Args...)
	p := LocalProvider{CLI: cli, ModelPath: model.Name()}
	got, err := p.Generate(context.Background(), "offline prompt")
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Args  []string
		Input string
	}
	if err := json.Unmarshal([]byte(got), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Args) != 11 {
		t.Fatalf("unexpected local arguments: %v", result.Args)
	}
	promptPath := result.Args[6]
	if _, err := os.Stat(promptPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("prompt file not cleaned up: %v", err)
	}
	want := []string{"--threads", "2", "--offline", "--model", model.Name(), "--file", promptPath, "--single-turn", "--no-display-prompt", "--simple-io", "--log-disable"}
	if !reflect.DeepEqual(result.Args, want) || !reflect.DeepEqual(cli.Args, original) || !strings.Contains(result.Input, "offline prompt") {
		t.Fatalf("local configuration changed: %+v", result)
	}
	for _, path := range []string{"", "nonexistent-ai-test-model", "."} {
		if _, err := (LocalProvider{CLI: cli, ModelPath: path}).Generate(context.Background(), "prompt"); err == nil || !strings.Contains(err.Error(), "model") {
			t.Fatalf("missing model error: %v", err)
		}
	}
	for _, arg := range []string{"--server-base=http://localhost", "-hf", "--model", "--file", "--prompt"} {
		if _, err := (LocalProvider{CLI: CLIProvider{Args: []string{arg}}, ModelPath: model.Name()}).Generate(context.Background(), "prompt"); err == nil {
			t.Fatalf("accepted override %q", arg)
		}
	}
}
