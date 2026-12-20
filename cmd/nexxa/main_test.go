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

func TestRunRejectsInvalidTrustedProxies(t *testing.T) {
	var stdout bytes.Buffer
	if err := run(context.Background(), []string{"--trusted-proxies", "127.0.0.1/32"}, func(string) string { return "" }, &stdout); err == nil {
		t.Fatal("expected error when --trusted-proxies is set without --trust-proxy")
	}
	if err := run(context.Background(), []string{"--trust-proxy", "--trusted-proxies", "not-a-cidr"}, func(string) string { return "" }, &stdout); err == nil {
		t.Fatal("expected error for invalid --trusted-proxies entry")
	}
}

func TestRunWarnsWhenTrustProxyWithoutExplicitTrustedProxies(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var stdout bytes.Buffer
	_ = run(ctx, []string{"--trust-proxy", "--data-dir", t.TempDir()}, func(string) string { return "" }, &stdout)

	out := stdout.String()
	if !strings.Contains(out, "level=WARN") || !strings.Contains(out, "trusted-proxies") {
		t.Errorf("expected startup WARN recommending --trusted-proxies, got:\n%s", out)
	}
}

func TestRunRejectsInvalidExposeOpenAPIEnv(t *testing.T) {
	var stdout bytes.Buffer
	err := run(context.Background(), nil, func(k string) string {
		if k == "NEXXA_EXPOSE_OPENAPI" {
			return "notabool"
		}
		return ""
	}, &stdout)
	if err == nil {
		t.Fatal("expected error for invalid NEXXA_EXPOSE_OPENAPI")
	}
}
