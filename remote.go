package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/pmezard/go-difflib/difflib"
	"golang.org/x/term"
)

const base = "/api/v1/stores/"

var uuidRE = regexp.MustCompile("^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$")

type functionInfo struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Code    string `json:"code"`
	Store   string `json:"store_id"`
	Current string `json:"current_version_id"`
}

func (info *functionInfo) UnmarshalJSON(data []byte) error {
	type wire functionInfo
	var value wire
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	value.ID = strings.ToLower(value.ID)
	value.Store = strings.ToLower(value.Store)
	value.Current = strings.ToLower(value.Current)
	*info = functionInfo(value)
	return nil
}

type revision struct {
	ID         string `json:"id"`
	Status     string `json:"status"`
	Diagnostic string `json:"compile_error"`
	Bytes      int    `json:"artifact_bytes"`
	bundle
}

func (o *options) interactive() bool {
	return o.human() && term.IsTerminal(int(os.Stdin.Fd()))
}

func (o *options) remote(ctx context.Context, p project, action string, args []string) error {
	c, err := newClient()
	if err != nil {
		return err
	}
	p.Store, p.ID = strings.ToLower(p.Store), strings.ToLower(p.ID)
	c.interactive = o.interactive()
	o.id = strings.ToLower(o.id)
	o.revision = strings.ToLower(o.revision)
	o.expected = strings.ToLower(o.expected)
	store := o.store
	if uuidRE.MatchString(store) {
		store = strings.ToLower(store)
	}
	if store == "" {
		store = p.Store
	}
	if store == "" && !o.json && (action == "list" || action == "pull" || action == "link" || action == "create") {
		if c.interactive {
			store, err = c.pickStore(ctx, os.Stdin, os.Stderr)
			if err != nil {
				return err
			}
		}
	}
	if store == "" || store == "." || store == ".." || strings.ContainsAny(store, "/\\?#") {
		return errors.New("specify --store or link a Function")
	}
	prefix := base + url.PathEscape(store)
	call := func(path string, payload any) error {
		var result any
		if err := c.request(ctx, path, payload, &result); err != nil {
			return err
		}
		return emit(result)
	}
	if action == "pull" {
		return o.pull(ctx, c, prefix, store)
	}
	if action == "list" {
		return call(fmt.Sprintf("%s/functions?page=%d", prefix, o.page), nil)
	}
	if action == "create" {
		if !o.confirm || p.ID != "" || p.flat {
			return errors.New("create needs an unlinked extension, --store and --yes")
		}
		var info functionInfo
		if err = c.request(ctx, prefix+"/functions", map[string]string{"code": p.Code, "type": p.Type}, &info); err != nil {
			return err
		}
		if info.Type != p.Type || !uuidRE.MatchString(info.Store) || !uuidRE.MatchString(info.ID) {
			return errors.New("unexpected function target")
		}
		p.Store, p.ID, p.Origin = info.Store, info.ID, c.origin
		if err = p.save(); err != nil {
			return err
		}
		return emit(info)
	}
	if action == "link" {
		if !uuidRE.MatchString(o.id) {
			return errors.New("link requires --id UUID")
		}
		var info functionInfo
		if err = c.request(ctx, prefix+"/functions/"+o.id, nil, &info); err != nil {
			return err
		}
		if info.Type != p.Type || !uuidRE.MatchString(info.Store) || info.ID != o.id {
			return errors.New("unexpected link target")
		}
		if p.ID != "" && (p.ID != info.ID || p.Store != info.Store || p.Origin != c.origin) {
			return errors.New("already linked to another target, clear manifest link explicitly")
		}
		p.Store, p.ID, p.Origin = info.Store, info.ID, c.origin
		if err = p.save(); err != nil {
			return err
		}
		return emit(info)
	}
	if p.Origin != c.origin || !uuidRE.MatchString(p.ID) || !uuidRE.MatchString(p.Store) {
		return errors.New("link this extension to the intended store and API origin first")
	}
	if store != p.Store {
		if uuidRE.MatchString(store) {
			return errors.New("another store is linked")
		}
		var resolved functionInfo
		if err = c.request(ctx, prefix+"/functions/"+p.ID, nil, &resolved); err != nil {
			return err
		}
		if resolved.Store != p.Store || resolved.ID != p.ID || resolved.Type != p.Type {
			return errors.New("another store is linked")
		}
		store = p.Store
		prefix = base + store
	}
	path := prefix + "/functions/" + p.ID
	versions := path + "/versions"
	fmt.Fprintln(os.Stderr, "Target", c.origin, store, p.Code, p.ID)
	get := func(id string) (revision, error) {
		var r revision
		if !uuidRE.MatchString(id) {
			return r, errors.New("expected version UUID")
		}
		err := c.request(ctx, versions+"/"+strings.ToLower(id), nil, &r)
		if err == nil && !strings.EqualFold(r.ID, id) {
			return revision{}, errors.New("unexpected version returned by the API")
		}
		return r, err
	}
	switch action {
	case "schema":
		info, err := p.fetchSchema(ctx, c, prefix)
		if err != nil {
			return err
		}
		dir := filepath.Join(p.dir, ".layers")
		return emit(map[string]any{"schema": filepath.Join(dir, "schema.json"), "graphql": filepath.Join(dir, "schema.graphql"), "limits": info.Limits})
	case "versions list":
		return call(fmt.Sprintf("%s?page=%d", versions, o.page), nil)
	case "versions show":
		if !uuidRE.MatchString(args[0]) {
			return errors.New("expected version UUID")
		}
		return call(versions+"/"+args[0], nil)
	case "versions diff":
		a, err := get(args[0])
		if err != nil {
			return err
		}
		b, err := get(args[1])
		if err != nil {
			return err
		}
		if o.json {
			return emit(diff(a.bundle, b.bundle))
		}
		fmt.Print(diff(a.bundle, b.bundle))
		return nil
	case "deploy", "diff":
		b, err := p.build()
		if err != nil {
			return err
		}
		if action == "deploy" {
			if err = p.check(b); err != nil {
				return err
			}
			// A dirty tree cannot be attributed to HEAD.
			clean, statusErr := exec.Command("git", "status", "--porcelain").Output()
			if git, err := exec.Command("git", "rev-parse", "HEAD").Output(); err == nil && statusErr == nil && len(clean) == 0 {
				b.Commit = strings.TrimSpace(string(git))
			}
		}
		var info functionInfo
		if err = c.request(ctx, path, nil, &info); err != nil {
			return err
		}
		if info.ID != p.ID || info.Store != p.Store || info.Type != p.Type {
			return errors.New("linked Function no longer matches the API response")
		}
		if info.Current == "" && action == "diff" {
			return errors.New("this Function has no live version")
		}
		if info.Current != "" {
			live, err := get(info.Current)
			if err != nil {
				return err
			}
			if action == "diff" {
				delta := diff(live.bundle, b)
				if o.json {
					return emit(map[string]any{"version": info.Current, "changed": delta != "", "diff": delta})
				}
				if delta == "" && o.human() {
					fmt.Println("Local build matches the live version.")
				} else {
					fmt.Print(delta)
				}
				return nil
			}
			if !o.json {
				fmt.Fprintln(os.Stderr, diff(live.bundle, b))
			}
		}
		var r revision
		uploadID, err := c.upload(ctx, path, p.Store, p.ID, b)
		if err != nil {
			return err
		}
		if err = c.request(ctx, versions, map[string]string{"upload_id": uploadID}, &r); err != nil {
			return err
		}
		if !uuidRE.MatchString(r.ID) {
			return errors.New("missing staged ID")
		}
		fmt.Fprintln(os.Stderr, "Staged", r.ID)
		if o.wait {
			deadline := time.Now().Add(2 * time.Minute)
			for r.Status == "compiling" {
				if time.Now().After(deadline) {
					return fmt.Errorf("still compiling %s", r.ID)
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(2 * time.Second):
				}
				r, err = get(r.ID)
				if err != nil {
					return err
				}
			}
		}
		if r.Status == "failed" {
			return fmt.Errorf("build %s failed: %s", r.ID, r.Diagnostic)
		}
		return emit(map[string]any{"id": r.ID, "status": r.Status, "artifact_bytes": r.Bytes, "live": info.Current, "git_sha": b.Commit})
	case "release", "rollback":
		r, err := get(o.revision)
		if err != nil {
			return err
		}
		if r.Status != "ready" {
			return errors.New("version must be ready")
		}
		var info functionInfo
		if err = c.request(ctx, path, nil, &info); err != nil {
			return err
		}
		if info.ID != p.ID || info.Store != p.Store || info.Type != p.Type {
			return errors.New("linked Function no longer matches the API response")
		}
		expected := info.Current
		var old bundle
		if expected != "" {
			live, err := get(expected)
			if err != nil {
				return err
			}
			old = live.bundle
		} else {
			expected = "none"
		}
		if !o.confirm || o.expected != expected {
			return fmt.Errorf("%s\nreview %s → %s, then confirm with --yes --expected-current %s", diff(old, r.bundle), expected, r.ID, expected)
		}
		var current any
		if info.Current != "" {
			current = info.Current
		}
		return call(path+"/releases", map[string]any{"version_id": o.revision, "expected_current_version_id": current})
	case "preview", "test":
		refs := strings.Split(o.products, ",")
		if len(refs) > 5 || o.products == "" {
			return errors.New("supply one to five --products")
		}
		payload := map[string]any{"products": refs}
		endpoint := path + "/inputs"
		var b bundle
		if action == "preview" {
			if !uuidRE.MatchString(o.revision) {
				return errors.New("supply --version UUID")
			}
			endpoint = versions + "/" + o.revision + "/previews"
		} else {
			b, err = p.build()
			if err != nil {
				return err
			}
			payload["input_query"] = b.Query
		}
		var result struct {
			Products []map[string]any `json:"products"`
		}
		if err = c.request(ctx, endpoint, payload, &result); err != nil {
			return err
		}
		failed := false
		for _, row := range result.Products {
			if action == "test" && row["error"] == nil {
				input, err := json.Marshal(row["input"])
				if err != nil {
					return err
				}
				start := time.Now()
				output, err := b.run(input, false)
				row["local_ms"] = float64(time.Since(start).Microseconds()) / 1000
				if err != nil {
					row["error"] = err.Error()
				} else {
					row["output"] = output
				}
			}
			if row["error"] != nil {
				failed = true
			}
		}
		if o.record {
			if failed || len(result.Products) != len(refs) {
				return errors.New("product test incomplete, no recordings saved")
			}
			dir, err := p.record(result.Products)
			if err != nil {
				return err
			}
			return emit(map[string]any{"recorded": len(result.Products), "directory": dir})
		}
		if err = emit(result); err != nil {
			return err
		}
		if failed {
			return errors.New("one or more products failed")
		}
		return nil
	}
	return errors.New("unknown action")
}

func diff(a, b bundle) string {
	lines := func(b bundle) []string {
		if b.Schema == nil {
			b.Schema = []field{}
		}
		schema, _ := json.MarshalIndent(b.Schema, "", "  ")
		return difflib.SplitLines(strings.TrimSpace(b.Query) + "\n" + string(schema) + "\n" + b.Source)
	}
	result, _ := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{A: lines(a), B: lines(b), FromFile: "before", ToFile: "after", Context: 3})
	return result
}

func (p project) fetchSchema(ctx context.Context, c *client, prefix string) (schemaInfo, error) {
	var spec json.RawMessage
	if err := c.request(ctx, prefix+"/function-schema", nil, &spec); err != nil {
		return schemaInfo{}, err
	}
	dir := filepath.Join(p.dir, ".layers")
	if err := writeProjectFile(filepath.Join(dir, "schema.json"), spec, 0600); err != nil {
		return schemaInfo{}, err
	}
	var info schemaInfo
	if err := json.Unmarshal(spec, &info); err != nil {
		return schemaInfo{}, err
	}
	if err := writeSDL(dir, info.Schema); err != nil {
		return schemaInfo{}, err
	}

	return info, nil
}
