package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCompileCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := command(context.Background(), []string{"compile", "-"}, strings.NewReader("say 42"), &stdout, &stderr)
	if err != nil || !strings.Contains(stdout.String(), "fmt.Println(42)") {
		t.Fatal(stdout.String(), stderr.String(), err)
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
