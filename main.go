package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

var version = "dev"

type options struct {
	code, store, id, template, revision, expected, products, input string
	batch, confirm, wait, json                                     bool
	page, iterations                                               int
	all, record                                                    bool
}

func emit(x any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(x)
}

func command(use, doc string, count int, run func(*cobra.Command, []string) error) *cobra.Command {
	return &cobra.Command{Use: use, Short: doc, Args: cobra.ExactArgs(count), RunE: run}
}

func root() *cobra.Command {
	o := new(options)
	r := &cobra.Command{Use: "layers", Short: "Build, test and release Layers Functions", Version: version, SilenceUsage: true, SilenceErrors: true}
	r.PersistentFlags().BoolVar(&o.json, "json", false, "emit machine-readable JSON errors and results")
	initCmd := command("init [DIRECTORY]", "Create a new Git project", 1, func(cmd *cobra.Command, args []string) error {
		dir, err := o.scaffoldArg(cmd, args, "Project directory", func(dir string) error {
			if strings.TrimSpace(dir) == "" {
				return errors.New("enter a directory name, for example my-functions")
			}
			if _, err := os.Lstat(dir); err == nil {
				return fmt.Errorf("%q already exists, choose a new directory", dir)
			}
			return nil
		})
		if err != nil {
			return err
		}
		if err := initRepo(dir, o.template); err != nil {
			return err
		}
		steps := projectSteps(dir, o.template == "")
		if o.human() {
			fmt.Printf("Created project in %q.\n\nNext steps\n  Enter the project directory\n  %s\n", dir, strings.Join(steps, "\n  "))
			return nil
		}
		return emit(map[string]string{"directory": dir, "next": strings.Join(steps, " && ")})
	})
	initCmd.Args = cobra.MaximumNArgs(1)
	initCmd.Flags().StringVar(&o.template, "template", "", "HTTPS Git URL with optional #tag or #branch")
	gen := &cobra.Command{Use: "generate"}
	var kind string
	generateCmd := command("function [CODE]", "Add a typed Function extension", 1, func(cmd *cobra.Command, args []string) error {
		code, err := o.scaffoldArg(cmd, args, "Function code (e.g. sale_badge)", validCode)
		if err != nil {
			return err
		}
		if err = generate(code, kind); err != nil {
			return err
		}
		if o.human() {
			fmt.Printf("Created %s in extensions/%s.\n  layers functions check --code %s\n", kind, code, code)
		}
		if o.json {
			return emit(map[string]string{"code": code, "type": kind})
		}
		return nil
	})
	generateCmd.Args = cobra.MaximumNArgs(1)
	generateCmd.Flags().StringVar(&kind, "type", calculatedAttribute, "Function type")
	gen.AddCommand(generateCmd)
	r.AddCommand(initCmd, gen, command("version", "Show CLI version", 0, func(*cobra.Command, []string) error {
		if o.human() {
			fmt.Println(version)
			return nil
		}
		return emit(version)
	}),
		command("doctor", "Check developer tools", 0, func(*cobra.Command, []string) error {
			result := map[string]string{"version": version, "platform": runtime.GOOS + "/" + runtime.GOARCH}
			for _, tool := range []string{"node", "npm", "git"} {
				out, err := exec.Command(tool, "--version").Output()
				if err != nil {
					return fmt.Errorf("install %s", tool)
				}
				result[tool] = strings.TrimSpace(string(out))
			}
			data, err := os.ReadFile("node_modules/typescript/package.json")
			if err != nil {
				return errors.New("run npm ci --ignore-scripts in your project")
			}
			var ts struct{ Version string }
			if json.Unmarshal(data, &ts) != nil || ts.Version != "5.9.3" {
				return errors.New("install the pinned TypeScript 5.9.3")
			}
			result["typescript"] = ts.Version
			if o.human() {
				fmt.Printf("Layers %s  %s\nNode %s  npm %s  TypeScript %s  %s\n", version, result["platform"], result["node"], result["npm"], result["typescript"], result["git"])
				return nil
			}
			return emit(result)
		}))
	auth := &cobra.Command{Use: "auth", Short: "Manage your Layers login"}
	r.AddCommand(auth)
	for name, desc := range map[string]string{"login": "Sign in through your browser", "logout": "Revoke the CLI session and clear local credentials", "status": "Check account access", "stores": "List granted stores"} {
		cmd := command(name, desc, 0, func(cmd *cobra.Command, _ []string) error {
			c, err := newClient()
			if err != nil {
				return err
			}
			switch name {
			case "login":
				c.loginStore, _ = cmd.Flags().GetString("store")
				if cmd.Flags().Changed("store") && c.loginStore == "" {
					return errors.New("provide a Shopify handle or myshopify.com domain for --store")
				}
				if err = c.login(cmd.Context()); err != nil {
					return err
				}
				return emit(map[string]any{"authenticated": true, "origin": c.origin})
			case "logout":
				return c.logout(cmd.Context())
			default:
				var out any
				c.interactive = name == "stores" && o.interactive()
				if err = c.request(cmd.Context(), fmt.Sprintf("/api/v1/stores?page=%d", o.page), nil, &out); err != nil {
					return err
				}
				if name == "status" {
					return emit(map[string]any{"origin": c.origin, "authenticated": true})
				}
				return emit(out)
			}
		})
		if name == "stores" {
			cmd.Flags().IntVar(&o.page, "page", 1, "page number")
		}
		if name != "stores" {
			alias := command(name, desc, 0, cmd.RunE)
			if name == "login" {
				for _, login := range []*cobra.Command{cmd, alias} {
					login.Flags().String("store", "", "search for a Shopify handle or shop domain and verify access after login")
				}
			}
			auth.AddCommand(alias)
		}
		r.AddCommand(cmd)
	}
	f := &cobra.Command{Use: "functions", Short: "Work with a single Function"}
	f.PersistentFlags().StringVar(&o.code, "code", "", "Function code")
	f.PersistentFlags().StringVar(&o.store, "store", "", "Shopify handle, shop domain or store UUID")
	_ = f.RegisterFlagCompletionFunc("code", func(_ *cobra.Command, _ []string, prefix string) ([]string, cobra.ShellCompDirective) {
		ps := discover()
		var codes []string
		for _, p := range ps {
			if p.err == nil && strings.HasPrefix(p.Code, prefix) {
				codes = append(codes, p.Code)
			}
		}
		return codes, cobra.ShellCompDirectiveNoFileComp
	})
	versions := &cobra.Command{Use: "versions", Short: "Inspect immutable versions"}
	f.AddCommand(versions)
	r.AddCommand(f)
	for name, desc := range map[string]string{
		"pull": "Import live JavaScript into a new extension", "diff": "Compare the live version with your local build", "benchmark": "Measure local fixture latency and JSON sizes",
		"create": "Register an empty Function and link it", "list": "List Functions in --store", "link": "Bind --id to this extension", "schema": "Download the store GraphQL schema and limits", "typegen": "Generate TypeScript from input.graphql and schema.json",
		"build": "Bundle TypeScript for hosted compilation", "test": "Run fixtures or --products locally", "check": "Generate types, check TypeScript, limits and fixtures", "run": "Run one JSON input", "dev": "Watch source, types and fixtures",
		"deploy": "Stage a new version without publishing", "preview": "Test a hosted version against --products", "release": "Activate a ready version", "rollback": "Reactivate an earlier version",
		"versions list": "List versions", "versions show": "Inspect version source and diagnostics", "versions diff": "Compare two version IDs",
	} {
		parent := f
		use := name
		count := 0
		if strings.HasPrefix(name, "versions ") {
			parent = versions
			use = strings.TrimPrefix(name, "versions ")
		}
		if name == "versions show" {
			count = 1
			use += " ID"
		}
		if name == "versions diff" {
			count = 2
			use += " FROM TO"
		}
		cmd := command(use, desc, count, func(cmd *cobra.Command, a []string) error { return o.execute(cmd.Context(), name, a) })
		flags := cmd.Flags()
		switch name {
		case "create":
			flags.BoolVar(&o.confirm, "yes", false, "confirm creation")
		case "benchmark":
			flags.IntVar(&o.iterations, "iterations", 20, "runs per fixture (1–1000)")
		case "check":
			flags.BoolVar(&o.all, "all", false, "check every extension and report all failures")
		case "link", "pull":
			flags.StringVar(&o.id, "id", "", "remote Function UUID")
		case "list", "versions list":
			flags.IntVar(&o.page, "page", 1, "page number")
		case "run":
			flags.StringVar(&o.input, "input", "input.json", "JSON file")
			flags.BoolVar(&o.batch, "batch", false, "map main over inputs")
		case "test", "preview":
			if name == "test" {
				flags.BoolVar(&o.record, "record", false, "save --products as private local fixtures")
			}
			flags.StringVar(&o.products, "products", "", "up to five comma-separated handles or IDs")
		case "deploy":
			flags.BoolVar(&o.wait, "wait", false, "wait up to two minutes for compilation")
		case "release", "rollback":
			flags.StringVar(&o.expected, "expected-current", "", "expected active ID or none")
			flags.BoolVar(&o.confirm, "yes", false, "confirm promotion")
		}
		if name == "release" || name == "rollback" || name == "preview" {
			flags.StringVar(&o.revision, "version", "", "version UUID")
		}
		parent.AddCommand(cmd)
	}
	addDocumentation(r, f, o)
	return r
}

func (o *options) execute(ctx context.Context, action string, args []string) error {
	if o.all {
		if o.code != "" {
			return errors.New("choose either --all or --code")
		}
		return o.checkAll(ctx)
	}
	if o.record && o.products == "" {
		return errors.New("--record requires --products")
	}
	if action == "list" || action == "pull" {
		return o.remote(ctx, project{}, action, args)
	}
	var pick func([]project) (project, error)
	if o.interactive() {
		pick = func(projects []project) (project, error) { return chooseExtension(ctx, os.Stdin, os.Stderr, projects) }
	}
	p, err := resolveProject(o.code, pick)
	if err != nil {
		return err
	}
	switch action {
	case "dev":
		if o.human() {
			fmt.Fprintf(os.Stderr, "Watching %s. Press Ctrl-C to stop.\n", p.Code)
		}
		return p.watch(ctx)
	case "test":
		if o.products != "" {
			return o.remote(ctx, p, action, args)
		}
	case "run", "build", "check", "typegen", "benchmark":
	default:
		return o.remote(ctx, p, action, args)
	}
	b, err := p.build()
	if err != nil {
		return err
	}
	switch action {
	case "benchmark":
		return o.benchmark(ctx, p, b)
	case "run":
		input, err := os.ReadFile(o.input)
		if err != nil {
			return err
		}
		v, err := b.run(input, o.batch)
		if err != nil {
			return err
		}
		return emit(v)
	case "build":
		dir := filepath.Join(p.dir, ".layers")
		if err = writeProjectFile(filepath.Join(dir, "function.js"), []byte(b.Source), 0600); err != nil {
			return err
		}
		payload, err := json.Marshal(b)
		if err != nil {
			return err
		}
		if err = writeProjectFile(filepath.Join(dir, "bundle.json"), payload, 0600); err != nil {
			return err
		}
	case "typegen":
		if _, statErr := os.Stat(filepath.Join(p.dir, "function.js")); !p.flat && statErr == nil {
			err = p.generateStarter(b)
		} else {
			err = p.types(b)
		}
		if err != nil {
			return err
		}
		file := filepath.Join(p.dir, "generated.d.ts")
		if o.human() {
			fmt.Printf("Generated %q\n", file)
		}
		if o.json {
			return emit(map[string]string{"types": file})
		}
		return nil
	case "test":
		err = p.test(b)
	case "check":
		err = p.check(b)
	}
	if err != nil {
		return err
	}
	if o.human() {
		fmt.Printf("%s passed · %s (%s)\nSource %d / 65536 bytes  ·  Query %d bytes\n", action, p.Code, p.Type, len(b.Source), len(b.Query))
		if action == "build" {
			fmt.Printf("Bundle %q\n", filepath.Join(p.dir, ".layers", "bundle.json"))
		}
		fmt.Println("Instruction counts are unavailable locally.")
		return nil
	}
	return emit(map[string]any{"code": p.Code, "type": p.Type, "source_bytes": len(b.Source), "source_limit": 65536, "instructions": nil, "instruction_metering": "unavailable", "input_limit": 4 << 20, "output_limit": 65536, "hosted_artifact_limit": 8 << 20, "query_bytes": len(b.Query), "passed": true})
}

// The source walker skips build artifacts in .layers. Track only this
// extension's recorded inputs and expectations underneath it.
func (p project) recordingStamp() string {
	var stamp strings.Builder
	paths, _ := filepath.Glob(filepath.Join(p.dir, ".layers", "recordings", "*", "*.json"))
	for _, path := range paths {
		if info, err := os.Stat(path); err == nil {
			fmt.Fprint(&stamp, path, info.ModTime(), info.Size())
		}
	}
	return stamp.String()
}

func (p project) watchStamps(dependencies []string) (string, string) {
	var src, fx strings.Builder
	fx.WriteString(p.recordingStamp())
	_ = filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "node_modules" || d.Name() == ".git" || d.Name() == ".layers" {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == "generated.d.ts" {
			return nil
		}
		if info, err := d.Info(); err == nil {
			target := &src
			if strings.Contains(path, "fixtures/") || strings.HasSuffix(path, "input.json") || strings.HasSuffix(path, "expected.json") {
				target = &fx
			}
			fmt.Fprint(target, path, info.ModTime(), info.Size())
		}
		return nil
	})

	// A resolved module can live outside the tree or inside node_modules.
	// Hash actual inputs so same-size edits with preserved mtimes count.
	for _, path := range dependencies {
		data, err := os.ReadFile(path)
		fmt.Fprint(&src, path, err, sha256.Sum256(data))
	}
	return src.String(), fx.String()
}

func (p project) watch(ctx context.Context) error {
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	var source, fixtures string
	var b bundle
	var buildErr error
	for {
		src, fx := p.watchStamps(b.dependencies)
		if source != src || fixtures != fx {
			changed := source != src
			source, fixtures = src, fx
			if changed {
				previous := b.dependencies
				b, buildErr = p.build()
				if buildErr != nil {
					b.dependencies = previous
				}
				source, fixtures = p.watchStamps(b.dependencies)
			}
			err := buildErr
			if err == nil {
				if changed {
					err = p.check(b)
				} else {
					err = p.test(b)
				}
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	cmd := root()
	if err := cmd.ExecuteContext(ctx); err != nil {
		if jsonMode, _ := cmd.PersistentFlags().GetBool("json"); jsonMode {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]string{"error": err.Error()})
		} else {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(1)
	}
}

func projectSteps(dir string, bundled bool) []string {
	steps := []string{"layers functions check --all"}
	if bundled {
		return append([]string{"npm ci --ignore-scripts", "layers doctor"}, steps...)
	}
	for _, name := range []string{"package-lock.json", "npm-shrinkwrap.json"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil && info.Mode().IsRegular() {
			return append([]string{"npm ci --ignore-scripts"}, steps...)
		}
	}
	return steps
}
