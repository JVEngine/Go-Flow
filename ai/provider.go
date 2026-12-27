// Package ai adapts optional external or installed local language models.
// Generated text must be validated by the caller and is never executed here.
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

const defaultLimit int64 = 1 << 20

// SystemInstruction restricts generation to the pure flow language.
const SystemInstruction = `Output only flow syntax, without explanations or markdown:
flow "name"
let identifier be Go-expression
say Go-expression
expect boolean-Go-expression
Use one statement per line, with no semicolons.
Use only pure expressions: literals, arithmetic, comparisons, booleans,
identifiers, len, and conversions int64, uint64, float64, string, bool.
Never emit imports, native Go blocks, function definitions, or side effects.
Correct obvious spelling mistakes and typos in the user's requested flow
while preserving their intended meaning; do not explain corrections in output.`

// GFlowSystemInstruction restricts generation to the readable GFlow language.
const GFlowSystemInstruction = `Output only readable GFlow syntax, without explanations or markdown:
Use sentence forms such as:
let total be 3 times 12
expect total is 36
say total
You may also use Go-keyword aliases: var, const, if/else, for, func, and return.
Use supported GFlow scalar expressions, homogeneous immutable list literals and
zero-based indexing, uppercase-named records with scalar fields and named
constructors, adjacent-dot field access, functions, decisions, loops, text
input, and optional leading requires/ensures function contracts. Contract conditions may use
parameters and (for ensures) result, but must not call functions. Do not output
entire lists.
Never emit imports, native Go blocks, or unsupported Go/JFlow features.
Correct obvious spelling mistakes and typos in the user's requested flow
while preserving their intended meaning; do not explain corrections in output.`

const instructionSeparator = "\n\nUser request:\n"

type Provider interface {
	Generate(context.Context, string) (string, error)
}

// HTTPProvider uses only the explicitly configured chat-completions URL.
// A zero MaxResponseBytes uses a 1 MiB limit.
type HTTPProvider struct {
	URL              string
	Model            string
	APIKey           string
	Client           *http.Client
	MaxResponseBytes int64
}

func (p HTTPProvider) Generate(ctx context.Context, prompt string) (string, error) {
	return p.GenerateWithInstruction(ctx, SystemInstruction, prompt)
}

// GenerateWithInstruction sends the instruction as the system message and the
// prompt as the user message.
func (p HTTPProvider) GenerateWithInstruction(ctx context.Context, instruction, prompt string) (string, error) {
	if instruction == "" {
		instruction = SystemInstruction
	}
	u, err := url.Parse(p.URL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Fragment != "" {
		return "", errors.New("AI HTTP endpoint must be an explicit http(s) URL without user information or fragment")
	}
	if strings.TrimSpace(p.Model) == "" {
		return "", errors.New("AI HTTP model is required")
	}
	limit, err := outputLimit(p.MaxResponseBytes)
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(struct {
		Model    string              `json:"model"`
		Messages []map[string]string `json:"messages"`
	}{
		Model: p.Model,
		Messages: []map[string]string{
			{"role": "system", "content": instruction},
			{"role": "user", "content": prompt},
		},
	})
	if err != nil {
		return "", fmt.Errorf("encode AI request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.URL, bytes.NewReader(body))
	if err != nil {
		return "", errors.New("could not construct AI HTTP request")
	}
	req.Header.Set("Content-Type", "application/json")
	if p.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	}
	client := http.Client{Timeout: 60 * time.Second}
	if p.Client != nil {
		client = *p.Client
	}
	// Never follow redirects: even same-host redirects can change the recipient.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		// Transport errors can contain endpoint query credentials.
		return "", errors.New("AI HTTP request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("AI HTTP endpoint returned status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("could not read AI HTTP response")
	}
	if int64(len(data)) > limit {
		return "", errors.New("AI HTTP response exceeds size limit")
	}
	var result struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
				Refusal string `json:"refusal"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Error json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return "", errors.New("AI HTTP endpoint returned invalid JSON")
	}
	if len(result.Error) != 0 && string(result.Error) != "null" {
		return "", errors.New("AI HTTP endpoint returned an API error")
	}
	if len(result.Choices) == 0 {
		return "", errors.New("AI HTTP response contains no choices")
	}
	choice := result.Choices[0]
	if choice.Message.Refusal != "" || (choice.FinishReason != "" && choice.FinishReason != "stop") {
		return "", errors.New("AI HTTP response was refused or incomplete")
	}
	if strings.TrimSpace(choice.Message.Content) == "" {
		return "", errors.New("AI HTTP response contains no text")
	}
	return choice.Message.Content, nil
}

// CLIProvider starts an executable directly, never a shell. Args are literal
// arguments; the instruction and prompt are supplied through standard input.
type CLIProvider struct {
	Command        string
	Args           []string
	MaxOutputBytes int64
}

func (p CLIProvider) Generate(ctx context.Context, prompt string) (string, error) {
	return p.GenerateWithInstruction(ctx, SystemInstruction, prompt)
}

// GenerateWithInstruction supplies the instruction and prompt through stdin.
func (p CLIProvider) GenerateWithInstruction(ctx context.Context, instruction, prompt string) (string, error) {
	if strings.TrimSpace(p.Command) == "" {
		return "", errors.New("AI CLI executable is required")
	}
	limit, err := outputLimit(p.MaxOutputBytes)
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, p.Command, p.Args...)
	cmd.Stdin = strings.NewReader(formatInstruction(instruction, prompt) + "\n")
	stdout, stderr := &boundedBuffer{limit: limit}, &boundedBuffer{limit: limit}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = time.Second
	err = cmd.Run()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if stdout.exceeded || stderr.exceeded {
		return "", errors.New("AI CLI output exceeds size limit")
	}
	if err != nil {
		// Do not expose arguments or stderr, which may contain private prompts.
		return "", errors.New("AI CLI execution failed; check the installed executable and its configuration")
	}
	if strings.TrimSpace(stdout.String()) == "" {
		return "", errors.New("AI CLI returned no text")
	}
	return stdout.String(), nil
}

type boundedBuffer struct {
	data     bytes.Buffer
	limit    int64
	exceeded bool
}

func (b *boundedBuffer) String() string { return b.data.String() }

func (b *boundedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	remaining := b.limit - int64(b.data.Len())
	if int64(n) > remaining {
		b.exceeded = true
		p = p[:int(remaining)]
	}
	_, _ = b.data.Write(p)
	return n, nil
}

func outputLimit(limit int64) (int64, error) {
	if limit == 0 {
		return defaultLimit, nil
	}
	if limit < 0 || limit >= 1<<63-1 {
		return 0, errors.New("AI output size limit must be positive and below MaxInt64")
	}
	return limit, nil
}

// LocalProvider wraps an installed llama.cpp-compatible CLI and an existing
// local model. It does not download models or bundle a trained model.
// CLI.Command defaults to llama-cli. A private prompt file in the OS temporary
// directory is removed after the subprocess exits. Additional CLI.Args must
// not select remote resources.
type LocalProvider struct {
	CLI       CLIProvider
	ModelPath string
}

func (p LocalProvider) Generate(ctx context.Context, prompt string) (string, error) {
	return p.GenerateWithInstruction(ctx, SystemInstruction, prompt)
}

// GenerateWithInstruction stores the requested instruction and prompt in the
// private prompt file used by the local model.
func (p LocalProvider) GenerateWithInstruction(ctx context.Context, instruction, prompt string) (string, error) {
	if strings.TrimSpace(p.ModelPath) == "" {
		return "", errors.New("local AI model path is required; install a compatible model first")
	}
	info, err := os.Stat(p.ModelPath)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("local AI model is missing or not a regular file; install a compatible model at the configured path")
	}
	for _, arg := range p.CLI.Args {
		flag := strings.SplitN(arg, "=", 2)[0]
		switch flag {
		case "--server-base", "--model-url", "-mu", "--hf-repo", "-hf", "-hfr", "--hf-file", "-hff", "--hf-token", "-hft", "--docker-repo", "-dr", "--model", "-m", "--file", "-f", "--prompt", "-p":
			return "", fmt.Errorf("local AI argument %q cannot override offline model or prompt configuration", flag)
		}
	}
	file, err := os.CreateTemp("", "gflow-ai-prompt-")
	if err != nil {
		return "", errors.New("could not create private local AI prompt file")
	}
	defer os.Remove(file.Name())
	_, writeErr := io.WriteString(file, formatInstruction(instruction, prompt)+"\n")
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		return "", errors.New("could not write private local AI prompt file")
	}
	cli := p.CLI
	if cli.Command == "" {
		cli.Command = "llama-cli"
	}
	cli.Args = append(append([]string(nil), cli.Args...),
		"--offline", "--model", p.ModelPath, "--file", file.Name(),
		"--single-turn", "--no-display-prompt", "--simple-io", "--log-disable")
	return cli.GenerateWithInstruction(ctx, instruction, prompt)
}

// Generator chooses external when configured, otherwise local. External
// failures never trigger a fallback or send the prompt to another provider.
type Generator struct {
	External Provider
	Local    Provider
	// Instruction overrides the generation rules; empty uses SystemInstruction.
	Instruction string
	Validate    func(string) error
}

func (g Generator) Generate(ctx context.Context, prompt string) (string, error) {
	if g.Validate == nil {
		return "", errors.New("AI output validation callback is required")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	provider := g.External
	if provider == nil {
		provider = g.Local
	}
	if provider == nil {
		return "", errors.New("no AI provider configured")
	}
	instruction := g.Instruction
	if instruction == "" {
		instruction = SystemInstruction
	}
	var text string
	var err error
	if instructed, ok := provider.(interface {
		GenerateWithInstruction(context.Context, string, string) (string, error)
	}); ok {
		text, err = instructed.GenerateWithInstruction(ctx, instruction, prompt)
	} else {
		text, err = provider.Generate(ctx, formatInstruction(instruction, prompt))
	}
	if err != nil {
		return "", fmt.Errorf("generate flow: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	text = stripFence(strings.TrimSpace(text))
	if text == "" {
		return "", errors.New("AI returned an empty flow")
	}
	if err := g.Validate(text); err != nil {
		return "", fmt.Errorf("invalid generated flow: %w", err)
	}
	return text, nil
}

func formatInstruction(instruction, prompt string) string {
	if instruction == "" {
		instruction = SystemInstruction
	}
	return instruction + instructionSeparator + prompt
}

func stripFence(text string) string {
	lines := strings.Split(text, "\n")
	if len(lines) < 3 || !strings.HasPrefix(lines[0], "```") || strings.Contains(lines[0][3:], "`") || strings.TrimSpace(lines[len(lines)-1]) != "```" {
		return text
	}
	for _, line := range lines[1 : len(lines)-1] {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			return text
		}
	}
	return strings.TrimSpace(strings.Join(lines[1:len(lines)-1], "\n"))
}
