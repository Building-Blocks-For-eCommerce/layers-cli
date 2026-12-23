package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestGuideLinks(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"docs"}, docsBase + "quickstart"},
		{[]string{"docs", "testing"}, docsBase + "testing"},
		{[]string{"functions", "check", "--help"}, "check --all --json"},
		{[]string{"functions", "release", "--help"}, docsBase + "releases"},
	} {
		cmd := root()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs(tc.args)
		if err := cmd.Execute(); err != nil || !strings.Contains(out.String(), tc.want) {
			t.Fatalf("%v: %v, %s", tc.args, err, out.String())
		}
	}
}

func TestGuideJSONAndInvalidTopic(t *testing.T) {
	cmd := root()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"docs", "ci", "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	var result map[string]string
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || result["topic"] != "ci" || result["url"] != docsBase+"ci" {
		t.Fatal(out.String())
	}
	for _, args := range [][]string{{"docs", "unknown"}, {"docs", "ci", "stores"}} {
		cmd := root()
		cmd.SetArgs(args)
		if err := cmd.Execute(); err == nil {
			t.Fatal(args)
		}
	}
}
