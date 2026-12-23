package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
	"golang.org/x/oauth2"
)

func starter(t *testing.T) project {
	t.Helper()
	t.Chdir(t.TempDir())
	if err := initRepo("shop/", ""); err != nil {
		t.Fatal(err)
	}
	t.Chdir("shop")
	p, err := selectProject("")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestStarter(t *testing.T) {
	p := starter(t)
	b, err := p.build()
	if err != nil {
		t.Fatal(err)
	}
	if err = p.test(b); err != nil {
		t.Fatal(err)
	}
	b.Query = "{ name: title priceRange { from } }"
	if err = p.types(b); err != nil {
		t.Fatal(err)
	}
	generated, err := os.ReadFile(filepath.Join(p.dir, "generated.d.ts"))
	if err != nil || !strings.Contains(string(generated), `"name": string | null`) {
		t.Fatal(string(generated), err)
	}
	for _, bad := range []string{"{ bogus }", "{ title { foo } }", "{ a:title a:title }", "{title(foo:BAR)}", "{ title @skip(if:true) }"} {
		b.Query = bad
		if p.types(b) == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	if err = generate("second", calculatedAttribute); err != nil {
		t.Fatal(err)
	}
	if generate("notyet", "future_type") == nil || generate("second", calculatedAttribute) == nil || generate("../bad", calculatedAttribute) == nil {
		t.Fatal("unsafe generate")
	}
	if _, err = selectProject(""); err == nil {
		t.Fatal("implicit target with multiple functions")
	}
}

func TestRunnerLimits(t *testing.T) {
	for _, tc := range []struct{ name, source, input string }{
		{"output", "function main(){return 'x'.repeat(65537)}", "{}"},
		{"input", "function main(){return 1}", strings.Repeat(" ", 4<<20) + "{}"},
		{"invalid output", "function main(){return false}", "{}"},
		{"throws", "function main(){throw Error('bad')}", "{}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := bundle{Source: tc.source, Schema: []field{{Name: "value", Type: "string"}}}
			if _, err := b.run([]byte(tc.input), false); err == nil {
				t.Fatal("accepted invalid fixture")
			}
		})
	}
}

func TestDeveloperFlow(t *testing.T) {
	p := starter(t)
	const store = "11111111-1111-4111-a111-111111111111"
	const id = "22222222-2222-4222-a222-222222222222"
	const v1 = "33333333-3333-4333-a333-333333333333"
	const v2 = "44444444-4444-4444-a444-444444444444"
	key := "tmp/function-uploads/" + store + "/" + id + "/" + v1 + ".json"
	prefix := base + store + "/functions/" + id
	live := v1
	promotions := 0
	var meta struct {
		Bytes  int
		SHA256 string
	}
	bucket := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Method != "POST" {
			t.Error("unexpected S3 credentials or method")
		}
		f, _, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			return
		}
		defer f.Close()
		data, err := io.ReadAll(f)
		var b bundle
		if err != nil || r.FormValue("key") != key || len(data) != meta.Bytes || fmt.Sprintf("%x", sha256.Sum256(data)) != meta.SHA256 || json.Unmarshal(data, &b) != nil || b.Query != "{ title }" || !strings.Contains(b.Source, "function main") || strings.Contains(b.Source, "import ") {
			t.Error("invalid S3 upload")
		}
		w.WriteHeader(204)
	}))
	defer bucket.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test" {
			t.Error("missing bearer")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET " + prefix, "GET " + base + "demo.myshopify.com/functions/" + id:
			fmt.Fprintf(w, `{"type":"calculated_attribute","store_id":%q,"id":%q,"current_version_id":%q}`, strings.ToUpper(store), strings.ToUpper(id), strings.ToUpper(live))
		case "POST " + prefix + "/uploads":
			d := json.NewDecoder(r.Body)
			d.DisallowUnknownFields()
			if d.Decode(&meta) != nil {
				t.Error("unexpected upload metadata")
			}
			digest, _ := hex.DecodeString(meta.SHA256)
			fmt.Fprintf(w, `{"upload_id":%q,"url":%q,"fields":{"key":%q,"x-amz-checksum-sha256":%q}}`, v1, bucket.URL, key, base64.StdEncoding.EncodeToString(digest))
		case "POST " + prefix + "/versions":
			var stage map[string]string
			if json.NewDecoder(r.Body).Decode(&stage) != nil || len(stage) != 1 || stage["upload_id"] != v1 {
				t.Error("expected upload ID only")
			}
			fmt.Fprintf(w, `{"id":%q,"status":"ready"}`, v2)
		case "GET " + prefix + "/versions/" + v1, "GET " + prefix + "/versions/" + v2:
			fmt.Fprintf(w, `{"id":%q,"status":"ready","source_code":"function main(){}"}`, filepath.Base(r.URL.Path))
		case "POST " + prefix + "/inputs", "POST " + prefix + "/versions/" + v2 + "/previews":
			fmt.Fprint(w, `{"products":[{"input":{"title":"tee"},"output":"TEE"}]}`)
		case "POST " + prefix + "/releases":
			var req map[string]any
			if json.NewDecoder(r.Body).Decode(&req) != nil || req["expected_current_version_id"] != live {
				t.Error("missing concurrency check")
			}
			live = req["version_id"].(string)
			promotions++
			fmt.Fprint(w, `{}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	t.Setenv("LAYERS_API_URL", server.URL)
	t.Setenv("LAYERS_TOKEN", "test")
	run := func(args ...string) error {
		cmd := root()
		cmd.SetArgs(append([]string{"functions"}, args...))
		return cmd.Execute()
	}
	must := func(args ...string) {
		t.Helper()
		if err := run(args...); err != nil {
			t.Fatal(err)
		}
	}
	must("link", "--store", strings.ToUpper(store), "--id", strings.ToUpper(id))
	if run("test", "--store", v1, "--products", "tee") == nil {
		t.Fatal("cross-store access")
	}
	must("test", "--store", "demo.myshopify.com", "--products", "tee")
	// Test a plain JS extension without requiring an npm installation in Go tests.
	b, err := p.build()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(filepath.Join(p.dir, "index.ts"), filepath.Join(p.dir, "saved.ts")); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(p.dir, "index.js"), []byte(strings.Replace(b.Source, "function main(", "export function main(", 1)), 0644); err != nil {
		t.Fatal(err)
	}
	must("deploy", "--wait")
	must("preview", "--version", v2, "--products", "tee")
	if run("release", "--version", v2, "--yes", "--expected-current", "none") == nil || promotions != 0 {
		t.Fatal("stale release")
	}
	must("release", "--version", v2, "--yes", "--expected-current", v1)
	must("rollback", "--version", strings.ToUpper(v1), "--yes", "--expected-current", strings.ToUpper(v2))
	if promotions != 2 || live != v1 {
		t.Fatal("rollback failed")
	}
}

func TestSessionRotation(t *testing.T) {
	keyring.MockInit()
	t.Setenv("LAYERS_TOKEN", "")
	t.Setenv("LAYERS_CLIENT_ID", "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("refresh_token") != "old" || r.FormValue("client_id") != cliClientID {
			t.Error("missing credentials")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"new","refresh_token":"rotated","expires_in":600}`)
	}))
	defer server.Close()
	t.Setenv("LAYERS_API_URL", server.URL)
	c, err := newClient()
	if err != nil {
		t.Fatal(err)
	}
	if err = c.save(session{Token: &oauth2.Token{AccessToken: "expired", Expiry: time.Now().Add(-time.Hour), RefreshToken: "old"}}); err != nil {
		t.Fatal(err)
	}
	got, err := c.token(context.Background())
	if err != nil || got != "new" {
		t.Fatal(err)
	}
	s, err := c.load()
	if err != nil || s.Token.RefreshToken != "rotated" {
		t.Fatal("rotation not persisted")
	}
}

func TestStoreSchema(t *testing.T) {
	t.Chdir(t.TempDir())
	dir := "."
	nodes := []node{{Path: "analytics", Children: []node{{Path: "analytics.views", Type: "integer", Args: []parameter{{Name: "period", Values: []string{"WEEK", "MONTH"}, Required: true}}}}}}
	if err := writeSDL(dir, nodes); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "schema.graphql"))
	if err != nil || !strings.Contains(string(raw), "views(period: Product_analytics_views_period!): Int") {
		t.Fatal(string(raw), err)
	}
	data, err := json.Marshal(schemaInfo{Schema: nodes})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(dir, ".layers"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, ".layers", "schema.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	p := project{dir: dir}
	if err = p.types(bundle{Query: "{ analytics { weekly: views(period: WEEK) } }"}); err != nil {
		t.Fatal(err)
	}
	if err = p.types(bundle{Query: "{ analytics { views } }"}); err == nil {
		t.Fatal("missing required argument")
	}
}

func TestMovedExtensionKeepsCode(t *testing.T) {
	p := starter(t)
	if err := os.Rename(p.dir, "extensions/renamed"); err != nil {
		t.Fatal(err)
	}
	if generate(p.Code, calculatedAttribute) == nil {
		t.Fatal("accepted duplicate code")
	}
	if _, err := selectProject(p.Code); err != nil {
		t.Fatal(err)
	}
}

func TestNamedObjectContract(t *testing.T) {
	p := starter(t)
	b := bundle{Query: "# title\n { title }", Schema: []field{{Name: "value", Type: "object"}}}
	if err := p.types(b); err != nil {
		t.Fatal(err)
	}
	output, err := os.ReadFile(filepath.Join(p.dir, "generated.d.ts"))
	if err != nil || !strings.Contains(string(output), `"value": Record<string, unknown> | null } | null`) {
		t.Fatal(string(output), err)
	}
	got, err := b.validate(map[string]any{"value": map[string]any{"color": "red"}})
	if err != nil || got.(map[string]any)["color"] != "red" {
		t.Fatal(got, err)
	}
}

func TestTemplateRetry(t *testing.T) {
	t.Chdir(t.TempDir())
	if initRepo("new", "invalid") == nil {
		t.Fatal("accepted invalid template")
	}
	if err := initRepo("new", ""); err != nil {
		t.Fatal(err)
	}
	if initRepo("new", "") == nil {
		t.Fatal("replaced existing project")
	}
}

func TestGitTemplate(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	src := filepath.Join(dir, "template")
	if err := initRepo(src, ""); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, ".gitignore"), []byte("local-settings\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "run"), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "."}, {"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "starter"}, {"tag", "v1"}} {
		cmd := exec.Command("git", append([]string{"-C", src, "-c", "core.hooksPath=/dev/null"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	if err := initRepo("project", src+"#v1"); err != nil {
		t.Fatal(err)
	}
	ignores, err := os.ReadFile("project/.gitignore")
	if err != nil || !strings.Contains(string(ignores), "local-settings") || !strings.Contains(string(ignores), ".layers/") {
		t.Fatal(err, string(ignores))
	}
	info, err := os.Stat("project/run")
	if err != nil || info.Mode().Perm()&0111 == 0 {
		t.Fatal("lost executable bit", err)
	}
}

func TestStorePicker(t *testing.T) {
	const selected = "11111111-1111-4111-a111-111111111111"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/stores" {
			t.Error(r.URL.Path)
		}
		if r.URL.Query().Get("page") == "1" {
			fmt.Fprint(w, `{"data":[{"id":"22222222-2222-4222-a222-222222222222","shop_domain":"first"},{"id":"11111111-1111-4111-a111-111111111111","shop_domain":"1.myshopify.com"}],"has_more":true}`)
			return
		}
		fmt.Fprintf(w, `{"data":[{"id":%q,"shop_domain":"second"}]}`, strings.ToUpper(selected))
	}))
	defer server.Close()
	t.Setenv("LAYERS_API_URL", server.URL)
	t.Setenv("LAYERS_TOKEN", "fixture")
	c, err := newClient()
	if err != nil {
		t.Fatal(err)
	}
	id, err := c.pickStore(context.Background(), strings.NewReader("n\n1\n"), io.Discard)
	if err != nil || id != selected {
		t.Fatal(id, err)
	}
	id, err = c.pickStore(context.Background(), strings.NewReader("n\nSecond.myshopify.com\n"), io.Discard)
	if err != nil || id != selected {
		t.Fatal(id, err)
	}
	if _, err = c.pickStore(context.Background(), strings.NewReader("1\n"), io.Discard); err == nil {
		t.Fatal("ambiguous numeric handle selected a store")
	}
	for _, input := range []string{"#2", "1.myshopify.com"} {
		if id, err := c.pickStore(context.Background(), strings.NewReader(input+"\n"), io.Discard); err != nil || id != selected {
			t.Fatal(id, err)
		}
	}
	if _, err = c.pickStore(context.Background(), strings.NewReader("0\n"), io.Discard); err == nil {
		t.Fatal("invalid choice selected a store")
	}
}

func TestProjectOutputStaysInsideCheckout(t *testing.T) {
	outside := t.TempDir()
	t.Chdir(t.TempDir())
	if err := os.Symlink(outside, ".layers"); err != nil {
		t.Fatal(err)
	}
	if writeProjectFile(".layers/bundle.json", []byte("data"), 0600) == nil {
		t.Fatal("followed external directory")
	}
	target := filepath.Join(outside, "target")
	if err := os.WriteFile(target, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, "generated.d.ts"); err != nil {
		t.Fatal(err)
	}
	if err := writeProjectFile("generated.d.ts", []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "old" {
		t.Fatal("overwrote linked file")
	}
}
