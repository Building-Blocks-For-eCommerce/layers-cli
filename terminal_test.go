package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
)

func TestPromptRetries(t *testing.T) {
	var out bytes.Buffer
	code, err := prompt(context.Background(), bufio.NewScanner(strings.NewReader("../bad\n sale_badge \n")), &out, "Code", validCode)
	if err != nil || code != "sale_badge" || !strings.Contains(out.String(), "lowercase") {
		t.Fatal(code, err, out.String())
	}
	if _, err = prompt(context.Background(), bufio.NewScanner(strings.NewReader("")), io.Discard, "Code", validCode); err == nil {
		t.Fatal("expected cancellation on EOF")
	}
}

func TestExtensionChoice(t *testing.T) {
	starter(t)
	if err := generate("sale", calculatedAttribute); err != nil {
		t.Fatal(err)
	}
	for input, want := range map[string]string{"0\n2\n": "title", "sale\n": "sale"} {
		p, err := resolveProject("", func(ps []project) (project, error) {
			return chooseExtension(context.Background(), strings.NewReader(input), io.Discard, ps)
		})
		if err != nil || p.Code != want {
			t.Fatal(p, err)
		}
	}
	if _, err := selectProject("missing"); err == nil || !strings.Contains(err.Error(), "sale, title") {
		t.Fatal(err)
	}
}

func TestScaffoldingDoesNotPromptInScripts(t *testing.T) {
	for _, args := range [][]string{{"init"}, {"generate", "function"}} {
		for _, ci := range []string{"true", ""} {
			t.Setenv("CI", ci)
			cmd := root()
			cmd.SetIn(strings.NewReader("unintended\n"))
			if ci == "" {
				cmd.SetArgs(append(args, "--json"))
			} else {
				cmd.SetArgs(args)
			}
			if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "usage:") {
				t.Fatal(args, err)
			}
		}
	}
}
