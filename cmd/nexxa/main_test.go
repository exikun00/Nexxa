package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestRunVersionFlag(t *testing.T) {
	var stdout bytes.Buffer
	err := run(context.Background(), []string{"--version"}, func(string) string { return "" }, &stdout)
	if err != nil {
		t.Fatalf("run(--version) unexpected error: %v", err)
	}
	out := stdout.String()
	for _, want := range []string{
		"Nexxa " + version,
		"exikun00 <frankcedano64@gmail.com>",
		"MIT",
		"https://github.com/exikun00/Nexxa",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("--version output missing %q:\n%s", want, out)
		}
	}
}
