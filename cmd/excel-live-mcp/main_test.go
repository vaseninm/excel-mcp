package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestCommandRequiresSubcommand(t *testing.T) {
	var stderr bytes.Buffer
	if code := run(context.Background(), nil, &bytes.Buffer{}, &stderr); code != 2 {
		t.Fatalf("exit code = %d, want usage error", code)
	}
	if got := stderr.String(); !strings.Contains(got, "Usage: excel-live-mcp") {
		t.Fatalf("stderr = %q", got)
	}
}

func TestCommandHelpAndUnknownCommand(t *testing.T) {
	for _, testCase := range []struct {
		arguments []string
		code      int
		contains  string
	}{
		{arguments: []string{"help"}, code: 0, contains: "Usage:"},
		{arguments: []string{"unknown"}, code: 2, contains: `unknown command "unknown"`},
	} {
		var stderr bytes.Buffer
		if code := run(context.Background(), testCase.arguments, &bytes.Buffer{}, &stderr); code != testCase.code {
			t.Fatalf("run(%v) = %d, want %d", testCase.arguments, code, testCase.code)
		}
		if !strings.Contains(stderr.String(), testCase.contains) {
			t.Fatalf("run(%v) stderr = %q", testCase.arguments, stderr.String())
		}
	}
}

func TestCommandRejectsNilContext(t *testing.T) {
	var stderr bytes.Buffer
	if code := run(nil, []string{"serve"}, &bytes.Buffer{}, &stderr); code != 1 {
		t.Fatalf("exit code = %d", code)
	}
	if !strings.Contains(stderr.String(), "context is required") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}
