package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

const docsBase = "https://docs.uselayers.com/developers/functions/"

func addDocumentation(root, functions *cobra.Command, o *options) {
	topics := []string{"quickstart", "authoring", "testing", "stores", "releases", "ci", "commands"}
	docs := &cobra.Command{
		Use:       "docs [topic]",
		Short:     "Print a developer guide URL",
		Long:      "Print a developer guide URL without opening a browser. Defaults to quickstart.\n\nTopics\n  " + strings.Join(topics, ", "),
		Example:   "  layers docs\n  layers docs releases",
		ValidArgs: topics,
		Args:      cobra.MatchAll(cobra.MaximumNArgs(1), cobra.OnlyValidArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			topic := "quickstart"
			if len(args) > 0 {
				topic = args[0]
			}
			url := docsBase + topic
			if o.json {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]string{"topic": topic, "url": url})
			}
			_, err := fmt.Fprintln(cmd.OutOrStdout(), url)
			return err
		},
	}
	root.AddCommand(docs)
	root.Example = "  layers init catalog-functions\n  layers docs quickstart"
	functions.Example = "  layers functions check --all\n  layers functions dev --code title\n  layers docs commands"
	for _, cmd := range functions.Commands() {
		topic := "authoring"
		switch cmd.Name() {
		case "test", "check", "dev", "benchmark", "run":
			topic = "testing"
		case "pull", "link", "create", "list", "schema":
			topic = "stores"
		case "deploy", "preview", "diff", "versions", "release", "rollback":
			topic = "releases"
		}
		cmd.Long = cmd.Short + ".\n\nGuide: " + docsBase + topic
		if cmd.Name() == "release" || cmd.Name() == "rollback" {
			cmd.Long = cmd.Short + ". Without --yes, review the proposed change without publishing.\nConfirm with --expected-current and --yes only after reviewing the live ID.\n\nGuide: " + docsBase + topic
		}
		cmd.Example = examples[cmd.Name()]
	}
}

var examples = map[string]string{
	"check":     "  layers functions check --code title\n  layers functions check --all --json",
	"test":      "  layers functions test --code title\n  layers functions test --code title --products the-complete-snowboard --record",
	"benchmark": "  layers functions benchmark --code title --iterations 100",
	"run":       "  layers functions run --code title --input extensions/title/fixtures/example.input.json",
	"deploy":    "  layers functions deploy --code title --wait",
	"release":   "  layers functions release --code title --version \"$VERSION\"",
	"rollback":  "  layers functions rollback --code title --version \"$PREVIOUS\"",
	"preview":   "  layers functions preview --code title --version \"$VERSION\" --products the-complete-snowboard",
	"pull":      "  layers functions pull --store \"$STORE\" --id \"$FUNCTION_ID\" --code imported",
}
