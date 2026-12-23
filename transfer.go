package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func (o *options) pull(ctx context.Context, c *client, prefix, store string) error {
	if !uuidRE.MatchString(o.id) {
		return errors.New("pull requires --id UUID from layers functions list")
	}
	if _, err := os.Stat("layers.toml"); err != nil || exec.Command("git", "rev-parse", "--show-toplevel").Run() != nil {
		return errors.New("run pull from a Layers Git project created with layers init")
	}
	path := prefix + "/functions/" + o.id
	var info functionInfo
	if err := c.request(ctx, path, nil, &info); err != nil {
		return err
	}
	if info.ID != o.id || !uuidRE.MatchString(info.Store) || uuidRE.MatchString(store) && store != info.Store || info.Type != calculatedAttribute {
		return errors.New("unexpected Function target")
	}
	if !uuidRE.MatchString(info.Current) {
		return errors.New("this Function has no live version")
	}
	code := o.code
	if code == "" {
		code = strings.TrimPrefix(info.Code, "calculated.")
	}
	if err := validCode(code); err != nil {
		return fmt.Errorf("choose a local --code: %w", err)
	}
	ps, err := projectsFor(code)
	if err != nil {
		return err
	}
	for _, p := range ps {
		if p.Code == code {
			return fmt.Errorf("%s already exists, choose a new --code", code)
		}
	}
	var r revision
	if err = c.request(ctx, path+"/versions/"+info.Current, nil, &r); err != nil {
		return err
	}
	if !strings.EqualFold(r.ID, info.Current) || r.Status != "ready" || r.Source == "" || len(r.Source) > 65536 {
		return errors.New("expected a ready version with source")
	}
	if r.Schema == nil {
		r.Schema = []field{}
	}
	schema, err := json.MarshalIndent(r.Schema, "", "  ")
	if err != nil {
		return err
	}
	p := project{manifest: manifest{Code: code, Type: info.Type, ID: info.ID, Store: info.Store, Origin: c.origin}, dir: filepath.Join("extensions", code)}
	root, err := os.OpenRoot(".")
	if err != nil {
		return err
	}
	defer root.Close()
	if err = root.MkdirAll("extensions", 0755); err != nil {
		return err
	}
	if err = root.Mkdir(p.dir, 0700); err != nil {
		return fmt.Errorf("create a new extension: %w", err)
	}
	done := false
	defer func() {
		if !done {
			root.RemoveAll(p.dir)
		}
	}()
	for name, data := range map[string][]byte{"function.js": []byte(r.Source), "input.graphql": []byte(r.Query), "schema.json": append(schema, '\n')} {
		if err = writeProjectFile(filepath.Join(p.dir, name), data, 0600); err != nil {
			return err
		}
	}
	if err = p.save(); err != nil {
		return err
	}
	done = true
	// Commit the source before generating optional files. A renamed
	// store field must not prevent developers from repairing the query.
	result := map[string]string{"code": code, "directory": p.dir, "version": r.ID}
	if err = p.preparePull(ctx, c, r); err != nil {
		result["warning"] = fmt.Sprintf("Source saved. Could not generate schema, types or fixture: %v. Review input.graphql and run layers functions schema --code %s, then layers functions typegen --code %s.", err, code, code)
		if o.human() {
			fmt.Fprintln(os.Stderr, result["warning"])
		}
	}
	if o.human() {
		fmt.Printf("Pulled %s into %s/function.js. Review the JavaScript before running it.\n", r.ID, p.dir)
		return nil
	}
	return emit(result)
}

func (p project) preparePull(ctx context.Context, c *client, r revision) error {
	// Pull must never execute downloaded JavaScript. Generate only input data
	// from the same validated selection that produces the TypeScript contract.
	if _, err := p.fetchSchema(ctx, c, base+p.Store); err != nil {
		return fmt.Errorf("fetch store schema: %w", err)
	}
	return p.generateStarter(r.bundle)
}

// Explicit typegen also recovers a pull whose query needed manual repair.
// Never replace a fixture the developer has already edited.
func (p project) generateStarter(b bundle) error {
	sample := map[string]any{}
	if err := p.generateTypes(b, sample); err != nil {
		return fmt.Errorf("generate input types: %w", err)
	}
	for _, path := range p.fixtures() {
		if strings.HasPrefix(path, filepath.Join(p.dir, ".layers", "recordings")+string(filepath.Separator)) {
			continue // Private recordings never travel with a fresh checkout.
		}
		if _, err := os.Lstat(path); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	data, err := json.MarshalIndent(sample, "", "  ")
	if err != nil {
		return err
	}
	if err = writeProjectFile(filepath.Join(p.dir, "fixtures", "starter.smoke.json"), append(data, '\n'), 0600); err != nil {
		return err
	}
	return nil
}

// Record only successful, complete runs. Never derive a path from product data.
func (p project) record(products []map[string]any) (string, error) {
	if len(products) == 0 {
		return "", errors.New("no inputs to record")
	}
	dir := filepath.Join(p.dir, ".layers", "recordings", rand.Text())
	root, err := os.OpenRoot(".")
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err = root.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return "", err
	}
	if err = root.Mkdir(dir, 0700); err != nil {
		return "", err
	}
	done := false
	defer func() {
		if !done {
			root.RemoveAll(dir)
		}
	}()
	for i, row := range products {
		if row["error"] != nil || row["input"] == nil {
			return "", errors.New("cannot record failed or missing input")
		}
		for kind, value := range map[string]any{"input": row["input"], "expected": row["output"]} {
			name := filepath.Join(dir, fmt.Sprintf("%02d.%s.json", i+1, kind))
			if err := exec.Command("git", "check-ignore", "-q", "--", name).Run(); err != nil {
				return "", errors.New("refusing to record product data: add .layers/ to .gitignore and ensure the path is untracked")
			}
			data, err := json.Marshal(value)
			if err != nil {
				return "", err
			}
			if err = writeProjectFile(name, data, 0600); err != nil {
				return "", err
			}
		}
	}
	done = true
	return dir, nil
}
