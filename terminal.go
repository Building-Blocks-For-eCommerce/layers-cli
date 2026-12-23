package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func (o *options) human() bool {
	return !o.json && os.Getenv("CI") == "" && term.IsTerminal(int(os.Stdout.Fd()))
}

// A prompt may read several lines when retrying a choice. Keep one scanner
// for the whole prompt, and let Ctrl-C cancel even while waiting on stdin.
func prompt(ctx context.Context, reader *bufio.Scanner, output io.Writer, label string, validate func(string) error) (string, error) {
	for {
		fmt.Fprint(output, label, "> ")
		scanned := make(chan bool, 1)
		go func() { scanned <- reader.Scan() }()
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case ok := <-scanned:
			if !ok {
				return "", errors.New("cancelled")
			}
		}
		value := strings.TrimSpace(reader.Text())
		if err := validate(value); err != nil {
			fmt.Fprintln(output, err)
			continue
		}
		return value, nil
	}
}

func (o *options) scaffoldArg(cmd *cobra.Command, args []string, label string, validate func(string) error) (string, error) {
	if len(args) == 1 {
		return args[0], validate(args[0])
	}
	if !o.interactive() {
		return "", fmt.Errorf("usage: %s", cmd.UseLine())
	}
	return prompt(cmd.Context(), bufio.NewScanner(cmd.InOrStdin()), cmd.ErrOrStderr(), label, validate)
}

func validCode(code string) error {
	if !codeRE.MatchString(code) {
		return errors.New("use 1–63 lowercase letters, numbers, underscores or hyphens, starting with a letter (for example sale_badge)")
	}
	return nil
}

func chooseExtension(ctx context.Context, input io.Reader, output io.Writer, projects []project) (project, error) {
	for i, p := range projects {
		fmt.Fprintf(output, "%d. %s (%s)\n", i+1, p.Code, p.Type)
	}
	var selected project
	_, err := prompt(ctx, bufio.NewScanner(input), output, "Select a Function by number or code", func(s string) error {
		for i, p := range projects {
			if s == p.Code || s == strconv.Itoa(i+1) {
				selected = p
				return nil
			}
		}
		return errors.New("choose one of the listed Functions")
	})
	return selected, err
}
