package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestHostedBatchSerialization(t *testing.T) {
	b := bundle{Source: `const result = {}; function main(input) { result.value = input; return result }`, Schema: []field{{Name: "value", Type: "string"}}}
	got, err := b.run([]byte(`["red","blue"]`), true)
	if err != nil || !reflect.DeepEqual(got, []any{"red", "blue"}) {
		t.Fatal(got, err)
	}
	for _, input := range []string{`["red",[]]`, `{}`, `null`} {
		if _, err := b.run([]byte(input), true); err == nil {
			t.Fatalf("accepted %s", input)
		}
	}
}

func TestHostedEntryErrors(t *testing.T) {
	p := starter(t)
	for _, code := range []string{"export async function main(){return 1}", "export function main( {", "export const main = () => 1"} {
		if err := os.WriteFile(filepath.Join(p.dir, "index.ts"), []byte(code), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := p.build(); err == nil {
			t.Fatal("accepted", code)
		}
	}
}

func TestTransitiveWatchAndFixtureReuse(t *testing.T) {
	p := starter(t)
	shared := filepath.Join("..", "shared.ts")
	write := func(name, code string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(code), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(shared, `export const suffix="!"`)
	write(filepath.Join(p.dir, "text.ts"), `import {suffix} from "../../../shared";export const tidy=(s:string)=>s+suffix`)
	b, err := p.build()
	if err != nil {
		t.Fatal(err)
	}
	if len(b.dependencies) != 3 {
		t.Fatal(b.dependencies)
	}
	data, err := json.Marshal(b)
	if err != nil || strings.Contains(string(data), "dependencies") {
		t.Fatal(string(data), err)
	}
	src, fx := p.watchStamps(b.dependencies)
	write(filepath.Join(p.dir, "fixtures", "example.expected.json"), `"new"`)
	src2, fx2 := p.watchStamps(b.dependencies)
	if src2 != src || fx2 == fx {
		t.Fatal("fixture-only change must reuse the bundle")
	}
	info, err := os.Stat(shared)
	if err != nil {
		t.Fatal(err)
	}
	write(shared, `export const suffix="?"`)
	if err = os.Chtimes(shared, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	src3, _ := p.watchStamps(b.dependencies)
	if src3 == src2 {
		t.Fatal("missed a transitive edit outside the project")
	}
	changed, err := p.build()
	if err != nil {
		t.Fatal(err)
	}
	got, err := changed.run([]byte(`{"title":"a"}`), false)
	if err != nil || got != "a?" {
		t.Fatal(got, err)
	}
}

func TestHostedCoercion(t *testing.T) {
	for _, tc := range []struct {
		kind      string
		raw, want any
	}{
		{"string", 42.0, "42"}, {"string", true, "1"}, {"string", false, ""}, {"number", " 1.2e2 ", 120.0},
	} {
		got, err := (bundle{Schema: []field{{Name: "value", Type: tc.kind}}}).validate(tc.raw)
		if err != nil || got != tc.want {
			t.Fatal(tc, got, err)
		}
	}
}
