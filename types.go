package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"
)

type parameter struct {
	Name     string
	Values   []string
	Required bool
}

type node struct {
	Args     []parameter
	Path     string
	Type     string
	Open     bool
	Children []node
}

type schemaInfo struct {
	Schema []node         `json:"schema"`
	Limits map[string]any `json:"limits"`
}

func scalar(kind string) string {
	switch kind {
	case "integer", "float":
		return "number"
	case "string", "boolean", "number":
		return kind
	case "object":
		return "Record<string, unknown>"
	case "array":
		return "unknown[]"
	}
	return "unknown"
}

func selection(set ast.SelectionSet, nodes []node, open bool, depth int, sample map[string]any) (string, error) {
	if depth > 6 {
		return "", errors.New("input selection exceeds 6 levels")
	}
	seen := map[string]bool{}
	fields := []string{}
	for _, item := range set {
		f, ok := item.(*ast.Field)
		if !ok || len(f.Directives) > 0 {
			return "", errors.New("fragments and directives are unsupported")
		}
		if seen[f.Alias] {
			return "", fmt.Errorf("duplicate field %s", f.Alias)
		}
		seen[f.Alias] = true
		for _, arg := range f.Arguments {
			switch arg.Value.Kind {
			case ast.EnumValue, ast.StringValue, ast.IntValue:
			default:
				return "", errors.New("use literal arguments")
			}
		}
		var n node
		for _, candidate := range nodes {
			if candidate.Path[strings.LastIndex(candidate.Path, ".")+1:] == f.Name {
				n = candidate
				break
			}
		}
		if n.Path == "" && !open {
			return "", fmt.Errorf("unknown field %s, refresh with layers functions schema", f.Name)
		}
		for _, arg := range f.Arguments {
			i := slices.IndexFunc(n.Args, func(a parameter) bool { return a.Name == arg.Name })
			if i < 0 {
				return "", fmt.Errorf("unknown argument %s on %s", arg.Name, f.Name)
			}
			if values := n.Args[i].Values; len(values) > 0 && !slices.Contains(values, arg.Value.Raw) {
				return "", fmt.Errorf("%s must be one of %v", arg.Name, values)
			}
		}
		for _, param := range n.Args {
			if param.Required && f.Arguments.ForName(param.Name) == nil {
				return "", fmt.Errorf("missing %s on %s", param.Name, f.Name)
			}
		}
		if sample != nil {
			sample[f.Alias] = exampleValue(n.Type)
		}
		typ := scalar(n.Type)
		if f.Name == "tags" || f.Name == "collectionTitles" {
			if n.Type == "array" {
				typ = "string[]"
			}
		}
		if len(f.SelectionSet) > 0 {
			if len(n.Children) == 0 && !n.Open && n.Path != "" {
				return "", fmt.Errorf("cannot select fields under %s", f.Name)
			}
			var nested map[string]any
			if sample != nil {
				nested = make(map[string]any)
			}
			child, err := selection(f.SelectionSet, n.Children, n.Open || n.Path == "", depth+1, nested)
			if err != nil {
				return "", err
			}
			if sample != nil {
				if n.Type == "array" {
					sample[f.Alias] = []any{nested}
				} else {
					sample[f.Alias] = nested
				}
			}
			typ = child
			if n.Type == "array" {
				typ += "[]"
			}
		}
		fields = append(fields, strconv.Quote(f.Alias)+": "+typ+" | null")
	}
	return "{ " + strings.Join(fields, "; ") + " }", nil
}

func exampleValue(kind string) any {
	switch kind {
	case "string":
		return "Example"
	case "integer", "float", "number":
		return 1
	case "boolean":
		return true
	case "object":
		return map[string]any{}
	case "array":
		return []any{}
	default:
		return nil
	}
}

func (p project) types(b bundle) error { return p.generateTypes(b, nil) }

func (p project) generateTypes(b bundle, sample map[string]any) error {
	if p.flat && b.Query == "" {
		return nil
	}
	doc, err := parser.ParseQuery(&ast.Source{Name: "input.graphql", Input: b.Query})
	if err != nil {
		return err
	}
	significant := strings.TrimSpace(b.Query)
	for strings.HasPrefix(significant, "#") {
		_, rest, _ := strings.Cut(significant, "\n")
		significant = strings.TrimSpace(rest)
	}
	if !strings.HasPrefix(significant, "{") || len(doc.Operations) != 1 || len(doc.Fragments) > 0 {
		return errors.New("input.graphql needs one anonymous selection set")
	}
	spec := schemaInfo{}
	cache, err := os.ReadFile(filepath.Join(p.dir, ".layers", "schema.json"))
	if err == nil {
		if err = json.Unmarshal(cache, &spec); err != nil {
			return err
		}
	} else if os.IsNotExist(err) {
		for _, name := range []string{"title", "vendor", "id", "handle", "productType", "bodyHtml", "publishedAt", "createdAt", "updatedAt"} {
			spec.Schema = append(spec.Schema, node{Path: name, Type: "string"})
		}
		spec.Schema = append(spec.Schema, node{Path: "tags", Type: "array"}, node{Path: "available", Type: "boolean"}, node{Path: "priceRange", Type: "object", Children: []node{{Path: "from", Type: "number"}, {Path: "to", Type: "number"}}})
	} else {
		return err
	}
	input, err := selection(doc.Operations[0].SelectionSet, spec.Schema, false, 1, sample)
	if err != nil {
		return err
	}
	output := "unknown"
	parts := []string{}
	allNullable := true
	for _, f := range b.Schema {
		typ := scalar(f.Type)
		if f.Nullable == nil || *f.Nullable {
			typ += " | null"
		} else {
			allNullable = false
		}
		if len(b.Schema) == 1 {
			// Hosted validation reads a named field from top-level objects.
			if f.Type == "object" {
				typ = "{ " + strconv.Quote(f.Name) + ": " + typ + " }"
			}
			output = typ
		} else {
			parts = append(parts, strconv.Quote(f.Name)+": "+typ)
		}
	}
	if len(parts) > 0 {
		output = "{ " + strings.Join(parts, "; ") + " }"
	}
	if allNullable && strings.HasPrefix(output, "{") {
		output += " | null"
	}
	return writeProjectFile(filepath.Join(p.dir, "generated.d.ts"), []byte("export type Input = "+input+"\nexport type Output = "+output+"\n"), 0644)
}

func (p project) check(b bundle) error {
	if err := p.types(b); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(p.dir, "index.ts")); err == nil {
		tsc := "node_modules/typescript/bin/tsc"
		if _, err = os.Stat(tsc); err != nil {
			return errors.New("run npm ci --ignore-scripts at project root to install TypeScript")
		}
		dir, err := os.MkdirTemp("", "layers-types")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		args := []string{tsc, "--strict", "--noEmit", "--target", "es2020", "--moduleResolution", "bundler", "--module", "esnext", "--lib", "es2020", "--typeRoots", dir, filepath.Join(p.dir, "index.ts")}
		if b.Query != "" {
			entry, _ := filepath.Abs(filepath.Join(p.dir, "index"))
			text := "import {main} from " + strconv.Quote(entry) + "; import type {Input, Output} from " + strconv.Quote(filepath.Join(filepath.Dir(entry), "generated")) + "; const check: (x: Input) => Output = main;"
			validation := filepath.Join(dir, "contract.ts")
			if err = os.WriteFile(validation, []byte(text), 0600); err != nil {
				return err
			}
			args = append(args, validation)
		}
		cmd := exec.Command("node", args...)
		cmd.Stdout = os.Stderr
		cmd.Stderr = os.Stderr
		if err = cmd.Run(); err != nil {
			return fmt.Errorf("type check: %w", err)
		}
	}
	return p.test(b)
}
