package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

const typescriptVersion = "5.9.3"

// Check the locked npm distribution without executing code from the checkout.
// A partial install can leave the manifest intact but lose the compiler.
func checkCompiler(root string) error {
	dir := filepath.Join(root, "node_modules", "typescript")
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	var manifest struct{ Version string }
	repair := "run npm ci --ignore-scripts in your project root"
	if err != nil || json.Unmarshal(data, &manifest) != nil || manifest.Version != typescriptVersion {
		return fmt.Errorf("expected TypeScript %s, %s", typescriptVersion, repair)
	}
	for _, f := range []struct{ file, digest string }{
		{"bin/tsc", "8d5fa5bd883fec0979fc2004f1fe1d99aef40570155d550eadc0b03b55513bf0"},
		{"lib/tsc.js", "2cffde0b8c6760dfb0b5b0382bbb7e00ba6a8b2d981b9205b256a700a481d983"},
		{"lib/_tsc.js", "e8f349eabd48486bdb2bf9dc1a00c89d58297270c54b745838879e2859194419"},
	} {
		b, err := os.ReadFile(filepath.Join(dir, f.file))
		if err != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != f.digest {
			return fmt.Errorf("TypeScript %s has a missing or modified %s, %s", typescriptVersion, f.file, repair)
		}
	}
	return nil
}
