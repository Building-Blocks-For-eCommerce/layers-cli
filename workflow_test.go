package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPullDiffAndRecord(t *testing.T) {
	starter(t)
	const store = "11111111-1111-4111-a111-111111111111"
	const id = "22222222-2222-4222-a222-222222222222"
	const version = "33333333-3333-4333-a333-333333333333"
	const source = "export default function main(product) { return product.title; }"
	path := base + store + "/functions/" + id
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET " + base + store + "/function-schema":
			if _, err := os.Stat("extensions/drift"); err == nil {
				fmt.Fprint(w, `{"schema":[{"path":"renamed","type":"string"}]}`)
				return
			}
			fmt.Fprint(w, `{"schema":[{"path":"title","type":"string"}]}`)
		case "GET " + path:
			fmt.Fprintf(w, `{"id":%q,"store_id":%q,"type":"calculated_attribute","code":"calculated.badge","current_version_id":%q}`, id, store, version)
		case "GET " + path + "/versions/" + version:
			fmt.Fprintf(w, `{"id":%q,"status":"ready","input_query":"{ title }","source_code":%q,"output_schema":[{"name":"value","type":"string"}]}`, version, source)
		case "POST " + path + "/inputs":
			fmt.Fprint(w, `{"products":[{"input":{"title":"private"}}]}`)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	t.Setenv("LAYERS_API_URL", server.URL)
	t.Setenv("LAYERS_TOKEN", "test")
	run := func(args ...string) error {
		cmd := root()
		cmd.SetArgs(append([]string{"functions", "--json"}, args...))
		return cmd.Execute()
	}
	if err := run("pull", "--store", store, "--id", id); err != nil {
		t.Fatal(err)
	}
	p, err := selectProject("badge")
	if err != nil {
		t.Fatal(err)
	}
	b, err := p.build()
	if err != nil || b.Source != source || p.ID != id {
		t.Fatal(err, b, p)
	}
	if err := p.check(b); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"generated.d.ts", ".layers/schema.graphql", "fixtures/starter.smoke.json"} {
		if _, err := os.Stat(filepath.Join(p.dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := run("diff", "--code", "badge"); err != nil {
		t.Fatal(err)
	}
	if err := run("test", "--code", "badge", "--products", "tee", "--record"); err != nil {
		t.Fatal(err)
	}
	if err := p.check(b); err != nil {
		t.Fatal(err)
	}
	var recorded string
	for _, file := range p.fixtures() {
		if strings.HasSuffix(file, ".smoke.json") {
			continue
		}
		recorded = file
		stat, err := os.Stat(file)
		if err != nil || stat.Mode().Perm() != 0600 || exec.Command("git", "check-ignore", "-q", file).Run() != nil {
			t.Fatal(file, err)
		}
	}
	stamp := p.recordingStamp()
	if err = os.WriteFile(recorded, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if stamp == "" || p.recordingStamp() == stamp {
		t.Fatal("watch ignored recording change")
	}
	file := filepath.Join(p.dir, "function.js")
	if err := os.WriteFile(file, []byte(source+" // edited"), 0600); err != nil {
		t.Fatal(err)
	}
	if run("pull", "--store", store, "--id", id) == nil {
		t.Fatal("overwrote existing project")
	}
	changed, err := p.build()
	if err != nil || !strings.Contains(diff(b, changed), "edited") {
		t.Fatal(err)
	}
	if err := run("pull", "--store", store, "--id", id, "--code", "drift"); err != nil {
		t.Fatal(err)
	}
	drift, err := selectProject("drift")
	if err != nil || drift.ID != id {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(drift.dir, "function.js")); err != nil || string(raw) != source {
		t.Fatal("lost source after schema drift")
	}
	if _, err := os.Stat(filepath.Join(drift.dir, "fixtures", "starter.smoke.json")); !os.IsNotExist(err) {
		t.Fatal("unexpected smoke input")
	}
	if err := os.WriteFile(filepath.Join(drift.dir, "input.graphql"), []byte("{ title: renamed }"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := drift.record([]map[string]any{{"input": map[string]any{"title": "personal"}, "output": "personal"}}); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"schema", "typegen", "check"} {
		if err := run(action, "--code", "drift"); err != nil {
			t.Fatal(err)
		}
	}
	fixture := filepath.Join(drift.dir, "fixtures", "starter.smoke.json")
	if raw, err := os.ReadFile(fixture); err != nil || !strings.Contains(string(raw), "Example") {
		t.Fatal("private recording displaced shareable fixture")
	}
	if err := os.WriteFile(fixture, []byte(`{"title":"edited"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run("typegen", "--code", "drift"); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(fixture); err != nil || !strings.Contains(string(raw), "edited") {
		t.Fatal("overwrote edited input")
	}
	if err := os.WriteFile(".gitignore", nil, 0644); err != nil {
		t.Fatal(err)
	}
	if run("test", "--code", "badge", "--products", "tee", "--record") == nil {
		t.Fatal("unignored recording")
	}
	if len(p.fixtures()) != 2 {
		t.Fatal("partial recording")
	}
}

func TestFixtureBenchmark(t *testing.T) {
	p := starter(t)
	b, err := p.build()
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range p.fixtures() {
		m, err := measure(t.Context(), b, file, 3)
		if err != nil || m.P50 <= 0 || m.P95 < m.P50 || m.Output == 0 || m.Input == 0 {
			t.Fatal(m, err)
		}
		if _, err := measure(t.Context(), b, file, 0); err == nil {
			t.Fatal("accepted zero runs")
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := measure(ctx, b, file, 1); err == nil {
			t.Fatal("ignored cancellation")
		}
	}
}

func TestAllChecksAndCompletion(t *testing.T) {
	starter(t)
	if err := generate("second", calculatedAttribute); err != nil {
		t.Fatal(err)
	}
	cmd, _, err := root().Find([]string{"functions", "check"})
	if err != nil {
		t.Fatal(err)
	}
	complete, ok := cmd.GetFlagCompletionFunc("code")
	if !ok {
		t.Fatal("missing completion")
	}
	values, _ := complete(cmd, nil, "se")
	if len(values) != 1 || values[0] != "second" {
		t.Fatal(values)
	}
	for _, code := range []string{"title", "second"} {
		if err = os.WriteFile("extensions/"+code+"/schema.json", []byte("null"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.WriteFile("extensions/second/layers.function.toml", []byte("broken"), 0644); err != nil {
		t.Fatal(err)
	}
	err = (&options{json: true}).checkAll(t.Context())
	if err == nil || !strings.Contains(err.Error(), "2 of 2") {
		t.Fatal(err)
	}
}

func TestRecordedFixtureFailures(t *testing.T) {
	p := starter(t)
	before := p.fixtures()
	_, err := p.record([]map[string]any{{"input": json.RawMessage("{}"), "output": true}, {"error": "missing"}})
	if err == nil || !slices.Equal(p.fixtures(), before) {
		t.Fatal("failed run left recordings")
	}
}

func TestRootManifestWithExtensions(t *testing.T) {
	p := starter(t)
	if err := os.Rename(filepath.Join(p.dir, "layers.function.toml"), "layers.function.toml"); err != nil {
		t.Fatal(err)
	}
	if err := generate("second", calculatedAttribute); err != nil {
		t.Fatal(err)
	}
	if root, err := selectProject("title"); err != nil || root.dir != "." {
		t.Fatal(root, err)
	}
	if err := generate("title", calculatedAttribute); err == nil {
		t.Fatal("duplicate root code")
	}
}

func TestPulledScriptEntry(t *testing.T) {
	p := starter(t)
	if err := os.Rename(filepath.Join(p.dir, "index.ts"), filepath.Join(p.dir, "original.ts")); err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{"", "export ", "export default "} {
		source := prefix + "function main(input){return input.title}"
		if err := os.WriteFile(filepath.Join(p.dir, "function.js"), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		b, err := p.build()
		if err != nil || b.Source != source {
			t.Fatal(prefix, err)
		}
		if got, err := b.run([]byte(`{"title":"Hello"}`), false); err != nil || got != "Hello" {
			t.Fatal(got, err)
		}
	}
	for _, bad := range []string{"function other(){}", "const main = 1", "const main = x => x.title", "function other(){ function main(){} }"} {
		if err := os.WriteFile(filepath.Join(p.dir, "function.js"), []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := p.build(); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	if delta := diff(bundle{Query: " { title } "}, bundle{Query: "{ title }", Schema: []field{}}); delta != "" {
		t.Fatal(delta)
	}
}

func TestOtherTypesReserveTheirCodesWithoutBlockingGeneration(t *testing.T) {
	p := starter(t)
	p.Type = "future_type"
	if err := p.save(); err != nil {
		t.Fatal(err)
	}
	if err := generate("second", calculatedAttribute); err != nil {
		t.Fatal(err)
	}
	if _, err := selectProject("second"); err != nil {
		t.Fatal(err)
	}
	if err := generate(p.Code, calculatedAttribute); err == nil {
		t.Fatal("reused reserved code")
	}
	if _, err := selectProject(p.Code); err == nil {
		t.Fatal("selected unsupported type")
	}
}

func TestSmokeInput(t *testing.T) {
	p := starter(t)
	spec := schemaInfo{Schema: []node{{Path: "variants", Type: "array", Children: []node{{Path: "variants.available", Type: "boolean"}}}}}
	raw, _ := json.Marshal(spec)
	if err := writeProjectFile(filepath.Join(p.dir, ".layers", "schema.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	sample := map[string]any{}
	if err := p.generateTypes(bundle{Query: "{ items: variants { inStock: available } }"}, sample); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(sample)
	if string(data) != `{"items":[{"inStock":true}]}` {
		t.Fatal(string(data))
	}
}

func TestSmokeDoesNotHideLegacy(t *testing.T) {
	p := project{dir: t.TempDir()}
	for _, name := range []string{"input.json", "expected.json", "fixtures/starter.smoke.json"} {
		path := filepath.Join(p.dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if files := p.fixtures(); len(files) != 2 || files[0] != filepath.Join(p.dir, "input.json") {
		t.Fatal(files)
	}
}

func TestProjectSteps(t *testing.T) {
	for _, name := range []string{"", "package-lock.json", "npm-shrinkwrap.json"} {
		dir := t.TempDir()
		want := []string{"layers functions check --all"}
		if name != "" {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
			want = append([]string{"npm ci --ignore-scripts"}, want...)
		}
		if got := projectSteps(dir, false); !slices.Equal(got, want) {
			t.Fatalf("template %q: got %v, want %v", name, got, want)
		}
	}
}
