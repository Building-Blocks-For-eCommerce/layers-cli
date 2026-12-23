package main

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

//go:embed starter/README.md starter/scripts/example.cjs starter/LICENSE starter/.github/workflows/types.yml starter/layers.toml starter/package*.json starter/extensions/title/*.ts starter/extensions/title/*.toml starter/extensions/title/*.graphql starter/extensions/title/*.json starter/extensions/title/fixtures/*.json
var templates embed.FS

const calculatedAttribute = "calculated_attribute"

var codeRE = regexp.MustCompile("^[a-z][a-z0-9_-]{0,62}$")

type manifest struct {
	Type   string `toml:"type"`
	Code   string `toml:"code"`
	Store  string `toml:"store,omitempty"`
	ID     string `toml:"function_id,omitempty"`
	Origin string `toml:"origin,omitempty"`
}

type project struct {
	manifest
	dir  string
	flat bool
}

func copyFiles(src fs.FS, dest string) error {
	return fs.WalkDir(src, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 || d.Name() == ".git" || d.Name() == ".env" {
			return fmt.Errorf("unsafe template file %s", path)
		}
		target := filepath.Join(dest, path)
		if d.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		if !d.Type().IsRegular() {
			return errors.New("only regular files allowed")
		}
		b, err := fs.ReadFile(src, path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0644|(info.Mode().Perm()&0111))
	})
}

func initRepo(dest, template string) error {
	dest = filepath.Clean(dest)
	if _, err := os.Lstat(dest); err == nil {
		return fmt.Errorf("%s already exists", dest)
	} else if !os.IsNotExist(err) {
		return err
	}
	temp, err := os.MkdirTemp(filepath.Dir(dest), ".layers-init-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	src, _ := fs.Sub(templates, "starter")
	if template != "" {
		remote, ref, _ := strings.Cut(template, "#")
		if !strings.HasPrefix(remote, "https://") && !filepath.IsAbs(remote) {
			return errors.New("template must be an HTTPS Git URL or absolute local path")
		}
		tmp, err := os.MkdirTemp("", "layers-template")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		args := []string{"-c", "core.hooksPath=/dev/null", "clone", "--depth=1", "--single-branch"}
		if ref != "" {
			args = append(args, "--branch", ref)
		}
		if out, err := exec.Command("git", append(args, "--", remote, tmp)...).CombinedOutput(); err != nil {
			return fmt.Errorf("clone template: %s", out)
		}
		if err = os.RemoveAll(filepath.Join(tmp, ".git")); err != nil {
			return err
		}
		src = os.DirFS(tmp)
	}
	if _, err := fs.Stat(src, "layers.toml"); err != nil {
		return err
	}
	if err := copyFiles(src, temp); err != nil {
		return err
	}
	ignore := filepath.Join(temp, ".gitignore")
	existing, err := os.ReadFile(ignore)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err = os.WriteFile(ignore, append(existing, []byte("\n.env*\n.layers/\nnode_modules/\n")...), 0644); err != nil {
		return err
	}
	if err = exec.Command("git", "-c", "core.hooksPath=/dev/null", "init", "-q", "-b", "main", "--", temp).Run(); err != nil {
		return err
	}
	return os.Rename(temp, dest)
}

func generate(code, kind string) error {
	if kind != calculatedAttribute {
		return fmt.Errorf("unsupported Function type %q", kind)
	}
	if err := validCode(code); err != nil {
		return err
	}
	if _, err := os.Stat("layers.toml"); err != nil {
		return errors.New("run from a Layers project root")
	}
	// A code is portable across directory renames.
	ps, err := projectsFor(code)
	if err != nil {
		return err
	}
	for _, p := range ps {
		if p.Code == code {
			return fmt.Errorf("code %q is already used in %s", code, p.dir)
		}
	}
	dir := filepath.Join("extensions", code)
	root, err := os.OpenRoot(".")
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.MkdirAll("extensions", 0755); err != nil {
		return err
	}
	if err := root.Mkdir(dir, 0755); err != nil {
		return err
	}
	src, _ := fs.Sub(templates, "starter/extensions/title")
	if err := copyFiles(src, dir); err != nil {
		return err
	}
	return (project{manifest: manifest{Code: code, Type: kind}, dir: dir}).save()
}

func (p project) save() error {
	b, err := toml.Marshal(p.manifest)
	if err != nil {
		return err
	}
	return writeProjectFile(filepath.Join(p.dir, "layers.function.toml"), b, 0644)
}

func selectProject(code string) (project, error) {
	return resolveProject(code, nil)
}

func resolveProject(code string, pick func([]project) (project, error)) (project, error) {
	ps, err := projectsFor(code)
	if err != nil {
		return project{}, err
	}
	if len(ps) == 0 && code == "" {
		return project{dir: ".", flat: true, manifest: manifest{Code: "local", Type: calculatedAttribute}}, nil
	}
	if code == "" {
		if len(ps) == 1 {
			return ps[0], nil
		}
		if pick != nil {
			return pick(ps)
		}
	}
	var codes []string
	for _, p := range ps {
		if p.Code == code {
			return p, nil
		}
		codes = append(codes, p.Code)
	}
	return project{}, fmt.Errorf("select a Function with --code CODE (available: %s)", strings.Join(codes, ", "))
}

// Only a matching manifest can block an explicitly selected code. Keep
// unrelated invalid entries visible to check --all and implicit selection.
func projectsFor(code string) ([]project, error) {
	var ps []project
	for _, item := range discover() {
		if item.err != nil {
			if code != "" && item.Code != code && item.readable {
				continue
			}
			return nil, item.err
		}
		ps = append(ps, item.project)
	}
	return ps, nil
}

type extension struct {
	project
	err      error
	readable bool
}

// Keep manifest errors per directory so check --all can finish the other checks.
func discover() []extension {
	paths, _ := filepath.Glob("extensions/*/layers.function.toml")
	if _, err := os.Lstat("layers.function.toml"); !os.IsNotExist(err) {
		paths = append(paths, "layers.function.toml")
	}
	var items []extension
	seen := map[string]bool{}
	for _, path := range paths {
		p := project{dir: filepath.Dir(path)}
		data, err := os.ReadFile(path)
		if err == nil {
			err = toml.Unmarshal(data, &p.manifest)
		}
		readable := err == nil
		if readable {
			switch {
			case !codeRE.MatchString(p.Code):
				err = errors.New("invalid code")
			case seen[p.Code]:
				err = fmt.Errorf("duplicate Function code %q", p.Code)
			default:
				seen[p.Code] = true
				if p.Type != calculatedAttribute {
					err = fmt.Errorf("requires type %q", calculatedAttribute)
				}
			}
		}
		if err != nil {
			err = fmt.Errorf("%s: %w", path, err)
		}
		items = append(items, extension{p, err, readable})
	}
	return items
}
