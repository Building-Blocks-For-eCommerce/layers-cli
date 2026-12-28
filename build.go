package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dop251/goja"
	"github.com/dop251/goja/ast"
	"github.com/dop251/goja/parser"
	"github.com/evanw/esbuild/pkg/api"
)

type field struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Nullable *bool  `json:"nullable,omitempty"`
}

type bundle struct {
	dependencies []string // Only for dev watch. Never serialized.
	localScript  string   // Only for evaluating pulled modules. Never uploaded or diffed.
	Type         string   `json:"type"`
	Source       string   `json:"source_code"`
	Query        string   `json:"input_query"`
	Schema       []field  `json:"output_schema"`
	Commit       string   `json:"git_sha,omitempty"`
}

var exports = regexp.MustCompile("(?s)\\nexport \\{\\s*main,?\\s*\\};\\s*$")

func (p project) build() (bundle, error) {
	b := bundle{Type: p.Type}
	if p.Type != calculatedAttribute {
		return b, fmt.Errorf("unsupported Function type %q", p.Type)
	}
	entry := filepath.Join(p.dir, "index.ts")
	if _, err := os.Stat(entry); os.IsNotExist(err) {
		entry = filepath.Join(p.dir, "index.js")
	}
	if _, err := os.Stat(entry); os.IsNotExist(err) && !p.flat {
		// Preserve the hosted source byte for byte, including any module exports.
		raw, err := os.ReadFile(filepath.Join(p.dir, "function.js"))
		if err != nil {
			return b, fmt.Errorf("expected index.ts, index.js or a pulled function.js in %s: %w", p.dir, err)
		}
		b.Source = string(raw)
		if len(raw) > 65536 {
			return b, errors.New("bundled source exceeds 64 KiB")
		}
		// Dashboard Functions may use export or export default. Transform in
		// memory without resolving imports from disk or running project code.
		script := api.Transform(b.Source+"\nexport {main as __layersEntry};", api.TransformOptions{Sourcefile: "function.js", Format: api.FormatESModule, Target: api.ES2020, Platform: api.PlatformNeutral})
		if len(script.Errors) > 0 {
			return b, errors.New(strings.Join(api.FormatMessages(script.Errors, api.FormatMessagesOptions{Kind: api.ErrorMessage}), "\n"))
		}
		// esbuild collects all exports in one trailing ESM block.
		js := string(script.Code)
		end := strings.LastIndex(js, "\nexport {")
		if end < 0 {
			return b, errors.New("expected a top-level function main(input)")
		}
		b.localScript = js[:end]
	} else {
		result := api.Build(api.BuildOptions{EntryPoints: []string{entry}, Bundle: true, Metafile: true, Write: false, Format: api.FormatESModule, Platform: api.PlatformNeutral, Target: api.ES2020, Charset: api.CharsetUTF8, LegalComments: api.LegalCommentsNone, TreeShaking: api.TreeShakingTrue})
		if len(result.Errors) > 0 {
			return b, errors.New(strings.Join(api.FormatMessages(result.Errors, api.FormatMessagesOptions{Kind: api.ErrorMessage}), "\n"))
		}
		var graph struct{ Inputs map[string]json.RawMessage }
		if err := json.Unmarshal([]byte(result.Metafile), &graph); err != nil {
			return b, err
		}
		for path := range graph.Inputs {
			b.dependencies = append(b.dependencies, path)
		}
		sort.Strings(b.dependencies)
		source := string(result.OutputFiles[0].Contents)
		if !exports.MatchString(source) || !strings.Contains(source, "function main(") {
			return b, errors.New("export exactly one named function main(input)")
		}
		b.Source = exports.ReplaceAllString(source, "\n")
	}
	if len(b.Source) > 65536 {
		return b, errors.New("bundled source exceeds 64 KiB")
	}
	if err := validateEntry(b.script()); err != nil {
		return b, err
	}
	query, err := os.ReadFile(filepath.Join(p.dir, "input.graphql"))
	if err != nil && !(p.flat && os.IsNotExist(err)) {
		return b, err
	}
	b.Query = strings.TrimSpace(string(query))
	if utf8.RuneCountInString(b.Query) > 8192 {
		return b, errors.New("query exceeds 8192 characters")
	}
	schema, err := os.ReadFile(filepath.Join(p.dir, "schema.json"))
	if err != nil && p.flat && os.IsNotExist(err) {
		return b, nil
	}
	if err != nil {
		return b, err
	}
	if err = json.Unmarshal(schema, &b.Schema); err != nil {
		return b, err
	}
	if len(b.Schema) > 32 || b.Schema == nil {
		return b, errors.New("schema must be a list of up to 32 fields")
	}
	seen := map[string]bool{}
	for _, f := range b.Schema {
		if f.Name == "" || seen[f.Name] {
			return b, errors.New("schema fields need unique names")
		}
		seen[f.Name] = true
		switch f.Type {
		case "string", "number", "boolean", "array", "object":
		default:
			return b, fmt.Errorf("invalid type %q", f.Type)
		}
	}
	return b, nil
}

func (b bundle) script() string {
	if b.localScript != "" {
		return b.localScript
	}
	return b.Source
}

func validateEntry(script string) error {
	program, err := parser.ParseFile(nil, "function.js", script, 0)
	if err != nil {
		return err
	}
	for _, stmt := range program.Body {
		fn, ok := stmt.(*ast.FunctionDeclaration)
		if !ok || fn.Function.Name == nil || fn.Function.Name.Name.String() != "main" {
			continue
		}
		if fn.Function.Async || fn.Function.Generator {
			return errors.New("main must be a synchronous function")
		}
		return nil
	}
	return errors.New("expected a top-level function main(input)")
}

// Match hosted scalar coercion without accepting JS-specific literals
// such as hex strings, Infinity, or truthy strings for booleans.
var decimal = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

func coerceField(f field, x any) (any, bool) {
	switch v := x.(type) {
	case nil:
		return nil, f.Nullable == nil || *f.Nullable
	case string:
		if f.Type == "number" {
			s := strings.Trim(v, " \r\n\t\v\f")
			if decimal.MatchString(s) {
				n, err := strconv.ParseFloat(s, 64)
				if err == nil {
					return n, true
				}
			}
		}
		return v, f.Type == "string"
	case bool:
		if f.Type == "string" {
			if v {
				return "1", true
			}
			return "", true
		}
		return v, f.Type == "boolean"
	case float64:
		if f.Type == "string" {
			if v == float64(int64(v)) && v < 1<<63 {
				return strconv.FormatInt(int64(v), 10), true
			}
			raw := strconv.FormatFloat(v, 'G', 14, 64)
			if mantissa, exponent, ok := strings.Cut(raw, "E"); ok {
				if !strings.Contains(mantissa, ".") {
					mantissa += ".0"
				}
				raw = mantissa + "E" + strings.Replace(exponent, "-0", "-", 1)
			}
			return raw, true
		}
		return v, f.Type == "number"
	case []any:
		return v, f.Type == "array" || f.Type == "object"
	case map[string]any:
		return v, f.Type == "object"
	}
	return x, false
}

func (b bundle) validate(v any) (any, error) {
	if len(b.Schema) == 0 {
		return v, nil
	}
	obj, isObj := v.(map[string]any)
	if !isObj && len(b.Schema) > 1 && v != nil {
		return nil, errors.New("expected object for multi-field schema")
	}
	out := map[string]any{}
	for _, f := range b.Schema {
		x := obj[f.Name]
		if !isObj {
			x = v
		}
		x, valid := coerceField(f, x)
		if !valid {
			return nil, fmt.Errorf("%s expected %s, got %T", f.Name, f.Type, x)
		}
		out[f.Name] = x
	}
	if len(b.Schema) == 1 {
		return out[b.Schema[0].Name], nil
	}
	if v == nil {
		return nil, nil
	}
	return out, nil
}

func (b bundle) run(input []byte, batch bool) (any, error) {
	if len(input) > 4<<20 {
		return nil, errors.New("input exceeds 4 MiB")
	}
	if !json.Valid(input) {
		return nil, errors.New("invalid input JSON")
	}
	vm := goja.New()
	vm.SetMaxCallStackSize(512)
	timer := time.AfterFunc(2*time.Second, func() { vm.Interrupt("fixture timed out") })
	defer timer.Stop()
	if err := vm.Set("__fixtureJSON", string(input)); err != nil {
		return nil, err
	}
	// The hosted batch wrapper serializes each result before the next call.
	// A reused object may change on the next iteration.
	expression := "JSON.stringify(main(JSON.parse(__fixtureJSON)))"
	if batch {
		if bytes.TrimSpace(input)[0] != '[' {
			return nil, errors.New("batch input must be a JSON array")
		}
		expression = `"[" + JSON.parse(__fixtureJSON).map(item => JSON.stringify(main(item)) ?? "null").join(",") + "]"`
	}
	value, err := vm.RunString(b.script() + "\n;" + expression)
	if err != nil {
		return nil, err
	}
	var output any
	if !goja.IsUndefined(value) {
		if len(value.String()) > 65536 {
			return nil, errors.New("output exceeds 64 KiB")
		}
		if err = json.Unmarshal([]byte(value.String()), &output); err != nil {
			return nil, err
		}
	}
	if !batch {
		return b.validate(output)
	}
	items, ok := output.([]any)
	if !ok {
		return nil, errors.New("expected array")
	}
	for i, item := range items {
		items[i], err = b.validate(item)
		if err != nil {
			return nil, err
		}
	}
	return items, nil
}

func (p project) fixtures() []string {
	files, _ := filepath.Glob(filepath.Join(p.dir, "fixtures", "*.input.json"))
	smoke, _ := filepath.Glob(filepath.Join(p.dir, "fixtures", "*.smoke.json"))
	recorded, _ := filepath.Glob(filepath.Join(p.dir, ".layers", "recordings", "*", "*.input.json"))
	legacy := filepath.Join(p.dir, "input.json")
	if _, err := os.Stat(legacy); len(files) == 0 && (err == nil || (len(recorded) == 0 && len(smoke) == 0)) {
		files = []string{legacy}
	}
	files = append(files, smoke...)
	return append(files, recorded...)
}

func (p project) test(b bundle) error {
	for _, path := range p.fixtures() {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		got, err := b.run(data, strings.HasSuffix(path, ".batch.input.json"))
		if err != nil {
			if strings.Contains(path, ".layers/recordings/") {
				return fmt.Errorf("%s: execution failed on recorded input", path)
			}
			return fmt.Errorf("%s: %w", path, err)
		}
		if strings.HasSuffix(path, ".smoke.json") {
			fmt.Fprintln(os.Stderr, "PASS", path, "(execution and output schema only)")
			continue
		}
		expected, err := os.ReadFile(strings.TrimSuffix(path, "input.json") + "expected.json")
		if err != nil {
			return err
		}
		var want any
		if err = json.Unmarshal(expected, &want); err != nil {
			return err
		}
		if !reflect.DeepEqual(want, got) {
			if strings.Contains(path, ".layers/recordings/") {
				return fmt.Errorf("%s: recorded result changed", path)
			}
			return fmt.Errorf("%s expected %s, got %v", path, bytes.TrimSpace(expected), got)
		}
		fmt.Fprintln(os.Stderr, "PASS", path)
	}
	return nil
}
