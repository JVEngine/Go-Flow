package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/JVEngine/Go-Flow/ai"
	"github.com/JVEngine/Go-Flow/flow"
)

const usage = `Usage: gflow <check|compile|build|run|generate> [flags] [file]

check     Validate a flow and type-check generated Go without running it.
compile   Write generated Go to stdout, or to a new file with -o.
build     Build a standalone executable (defaults to the source basename).
run       Validate, build, and explicitly execute a flow.
generate  Translate a prompt to a validated flow; never execute it.

Common flags (before the file):
  -language auto Select gflow or legacy flow (stdin defaults to flow).
  -package name  Compile readable GFlow to an importable Go package.
  -go-package path Allow a Go package for readable GFlow imports (repeatable).
  -allow-go       Permit trusted native Go (not sandboxed).
  -o path        Write to a new file, never overwrite existing files.
  -timeout 2m    Bound compilation, execution, or generation.

Generation flags:
  -ai bool           Enable generation (default true; -ai=false disables it).
  -prompt text       Intent to translate (otherwise read stdin).
  -endpoint URL      OpenAI-compatible chat-completions endpoint.
  -model name        External model name.
  -llm-cli path      External LLM executable accepting stdin.
  -llm-arg value     Literal CLI argument (repeatable).
  -local-cli path    Local llama.cpp executable (default llama-cli).
  -local-model path  Installed offline GGUF model.

Environment defaults: GFLOW_LLM_ENDPOINT, GFLOW_LLM_MODEL, GFLOW_LLM_CLI,
GFLOW_LOCAL_CLI, GFLOW_LOCAL_MODEL. HTTP credentials: GFLOW_API_KEY.
Review generated flows before running them.`

type arguments []string

func (a *arguments) String() string { return strings.Join(*a, " ") }
func (a *arguments) Set(value string) error {
	*a = append(*a, value)
	return nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := command(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "gflow:", err)
		os.Exit(1)
	}
}

func command(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		_, err := fmt.Fprintln(stdout, usage)
		return err
	}
	action := args[0]
	switch action {
	case "check", "compile", "build", "run", "generate":
	default:
		return fmt.Errorf("unknown command %q; use gflow help", action)
	}
	flags := flag.NewFlagSet(action, flag.ContinueOnError)
	flags.SetOutput(stderr)
	allowGo := flags.Bool("allow-go", false, "permit trusted native Go")
	language := flags.String("language", "auto", "source language: auto, gflow, or flow")
	packageName := flags.String("package", "", "compile readable GFlow to a named Go package")
	var goPackages arguments
	flags.Var(&goPackages, "go-package", "explicitly allow a Go package for readable imports (repeatable)")
	enableAI := flags.Bool("ai", true, "enable AI generation")
	output := flags.String("o", "", "new output file")
	timeout := flags.Duration("timeout", 2*time.Minute, "operation timeout")
	prompt := flags.String("prompt", "", "intent to translate")
	endpoint := flags.String("endpoint", os.Getenv("GFLOW_LLM_ENDPOINT"), "chat-completions URL")
	model := flags.String("model", os.Getenv("GFLOW_LLM_MODEL"), "external model")
	cli := flags.String("llm-cli", os.Getenv("GFLOW_LLM_CLI"), "external LLM executable")
	localCLI := flags.String("local-cli", os.Getenv("GFLOW_LOCAL_CLI"), "offline LLM executable")
	localModel := flags.String("local-model", os.Getenv("GFLOW_LOCAL_MODEL"), "offline model file")
	var cliArgs arguments
	flags.Var(&cliArgs, "llm-arg", "literal argument to the external CLI (repeatable)")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *timeout <= 0 {
		return errors.New("timeout must be positive")
	}
	if *language != "auto" && *language != "flow" && *language != "gflow" {
		return errors.New("language must be auto, gflow, or flow")
	}
	if *packageName != "" && (action != "compile" || *allowGo) {
		return errors.New("-package requires compile without -allow-go")
	}
	if action == "generate" && len(goPackages) > 0 {
		return errors.New("-go-package is not supported by generate")
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	if action == "generate" {
		if !*enableAI {
			return errors.New("AI generation is disabled (-ai=false)")
		}
		if flags.NArg() != 0 || *allowGo {
			return errors.New("generate takes no file argument and never permits native Go")
		}
		if *endpoint != "" && *cli != "" {
			return errors.New("select only one external provider: endpoint or llm-cli")
		}
		if len(cliArgs) > 0 && *cli == "" {
			return errors.New("llm-arg requires llm-cli")
		}
		if *prompt == "" {
			value, err := readLimitedContext(ctx, stdin)
			if err != nil {
				return err
			}
			*prompt = value
		}
		if strings.TrimSpace(*prompt) == "" {
			return errors.New("a nonempty prompt is required")
		}
		if len(*prompt) > 1<<20 {
			return errors.New("prompt exceeds the 1 MiB limit")
		}
		generationLanguage := *language
		if generationLanguage == "auto" {
			generationLanguage = "flow"
			if filepath.Ext(*output) == ".gflow" || filepath.Ext(*output) == ".jflow" {
				generationLanguage = "gflow"
			}
		}
		instruction := ai.SystemInstruction
		validate := func(source string) error {
			_, err := flow.Compile(source)
			return err
		}
		if generationLanguage == "gflow" {
			instruction = ai.GFlowSystemInstruction
			validate = func(source string) error {
				_, err := flow.CompileGFlow(source)
				return err
			}
		}
		generator := ai.Generator{Instruction: instruction, Validate: validate}
		if *endpoint != "" {
			generator.External = ai.HTTPProvider{URL: *endpoint, Model: *model, APIKey: os.Getenv("GFLOW_API_KEY")}
		} else if *cli != "" {
			generator.External = ai.CLIProvider{Command: *cli, Args: cliArgs}
		}
		if *localModel != "" {
			generator.Local = ai.LocalProvider{
				CLI: ai.CLIProvider{Command: *localCLI}, ModelPath: *localModel,
			}
		}
		source, err := generator.Generate(ctx, *prompt)
		if err != nil {
			if generator.External == nil {
				return fmt.Errorf("%w\nChoose another LLM: rerun with -endpoint URL or -llm-cli COMMAND (external), "+
					"or -local-model PATH with -local-cli COMMAND (another local model); "+
					"or write the flow by hand and use gflow check", err)
			}
			return err
		}
		return writeOutput(*output, source+"\n", stdout)
	}
	if flags.NArg() != 1 {
		return errors.New("provide exactly one .gflow file, or - for stdin")
	}
	if (action == "check" || action == "run") && *output != "" {
		return errors.New("-o is only supported by compile, build, and generate")
	}
	input := flags.Arg(0)
	if action == "build" && *output == "" {
		if input == "-" {
			return errors.New("build from stdin requires -o for the executable")
		}
		ext := filepath.Ext(input)
		if ext != ".gflow" && ext != ".jflow" && ext != ".flow" {
			return errors.New("build requires -o when the source has no recognized flow extension")
		}
		*output = strings.TrimSuffix(input, ext)
		if runtime.GOOS == "windows" {
			*output += ".exe"
		}
	}
	var reader io.Reader = stdin
	if input != "-" {
		file, err := openInput(ctx, input)
		if err != nil {
			return err
		}
		defer file.Close()
		reader = file
	}
	source, err := readLimitedContext(ctx, reader)
	if err != nil {
		return err
	}
	selectedLanguage := *language
	if selectedLanguage == "auto" {
		selectedLanguage = "flow"
		if filepath.Ext(input) == ".gflow" || filepath.Ext(input) == ".jflow" {
			selectedLanguage = "gflow"
		}
	}
	if len(goPackages) > 0 && selectedLanguage != "gflow" {
		return errors.New("-go-package requires the readable gflow language")
	}
	var generated string
	sourceName := input
	if input != "-" {
		sourceName, err = filepath.Abs(input)
		if err != nil {
			return err
		}
	}
	gflowOptions := flow.GFlowOptions{
		SourceName: sourceName,
		GoPackages: goPackages,
		ResolveModule: func(from, importPath string) (string, string, error) {
			if from == "-" {
				return "", "", errors.New("relative source imports require a file input")
			}
			relative := filepath.Clean(filepath.FromSlash(importPath))
			if filepath.IsAbs(relative) || relative == "." || filepath.Ext(relative) != ".gflow" {
				return "", "", errors.New("source module path must be a relative .gflow path")
			}
			modulePath := filepath.Join(filepath.Dir(from), relative)
			resolved, err := filepath.Abs(modulePath)
			if err != nil {
				return "", "", err
			}
			rootDir, err := filepath.EvalSymlinks(filepath.Dir(sourceName))
			if err != nil {
				return "", "", err
			}
			realPath, err := filepath.EvalSymlinks(resolved)
			if err != nil {
				return "", "", err
			}
			withinRoot, err := filepath.Rel(rootDir, realPath)
			if err != nil || withinRoot == ".." || strings.HasPrefix(withinRoot, ".."+string(filepath.Separator)) {
				return "", "", errors.New("source module path must remain inside the source directory")
			}
			file, err := openInput(ctx, realPath)
			if err != nil {
				return "", "", err
			}
			defer file.Close()
			source, err := readLimitedContext(ctx, file)
			if err != nil {
				return "", "", err
			}
			return realPath, source, nil
		},
	}
	if *packageName != "" {
		if selectedLanguage != "gflow" {
			return errors.New("-package requires the readable gflow language")
		}
		generated, err = flow.CompileGFlowLibraryWithOptions(source, *packageName, gflowOptions)
	} else if selectedLanguage == "gflow" {
		if *allowGo {
			return errors.New("-allow-go applies only to the legacy flow language")
		}
		generated, err = flow.CompileGFlowWithOptions(source, gflowOptions)
	} else {
		generated, err = flow.CompileWithOptions(source, flow.Options{AllowGo: *allowGo})
	}
	if err != nil {
		return err
	}
	if action == "compile" {
		return writeOutput(*output, generated, stdout)
	}
	dir, err := os.MkdirTemp("", "gflow-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "main.go")
	if err := os.WriteFile(path, []byte(generated), 0600); err != nil {
		return err
	}
	binary := filepath.Join(dir, "app")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, path)
	build.Stdout, build.Stderr = stdout, stderr
	build.WaitDelay = time.Second
	if err := build.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("Go build failed: %w", err)
	}
	switch action {
	case "check":
		_, err = fmt.Fprintln(stdout, "Flow is valid.")
		return err
	case "build":
		in, err := os.Open(binary)
		if err != nil {
			return err
		}
		defer in.Close()
		return createOutput(*output, in, 0755)
	case "run":
		run := exec.CommandContext(ctx, binary)
		run.Stdin, run.Stdout, run.Stderr = stdin, stdout, stderr
		run.WaitDelay = time.Second
		if err := run.Run(); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("flow execution failed: %w", err)
		}
	}
	return nil
}

func readLimited(reader io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(reader, (1<<20)+1))
	if err != nil {
		return "", err
	}
	if len(data) > 1<<20 {
		return "", errors.New("input exceeds the 1 MiB limit")
	}
	return string(data), nil
}

func openInput(ctx context.Context, path string) (*os.File, error) {
	type result struct {
		file *os.File
		err  error
	}
	done := make(chan result)
	go func() {
		file, err := os.Open(path)
		select {
		case done <- result{file, err}:
		case <-ctx.Done():
			if file != nil {
				file.Close()
			}
		}
	}()
	select {
	case r := <-done:
		return r.file, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func readLimitedContext(ctx context.Context, reader io.Reader) (string, error) {
	type result struct {
		text string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		text, err := readLimited(reader)
		done <- result{text, err}
	}()
	select {
	case r := <-done:
		return r.text, r.err
	case <-ctx.Done():
		if closer, ok := reader.(io.Closer); ok {
			closer.Close()
		}
		return "", ctx.Err()
	}
}

func writeOutput(path, text string, stdout io.Writer) error {
	if path == "" {
		_, err := io.WriteString(stdout, text)
		return err
	}
	return createOutput(path, strings.NewReader(text), 0600)
}

func createOutput(path string, reader io.Reader, mode os.FileMode) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(file, reader)
	closeErr := file.Close()
	if copyErr != nil || closeErr != nil {
		os.Remove(path)
		return errors.Join(copyErr, closeErr)
	}
	return nil
}
