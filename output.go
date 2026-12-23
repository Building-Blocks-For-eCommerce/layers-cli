package main

import (
	"crypto/rand"
	"os"
	"path/filepath"
)

// Write a new inode inside the project, then replace the directory entry.
// Neither parent symlinks nor existing file links can redirect a write outside.
func writeProjectFile(path string, data []byte, mode os.FileMode) error {
	root, err := os.OpenRoot(".")
	if err != nil {
		return err
	}
	defer root.Close()
	dir := filepath.Dir(path)
	if err = root.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if old, statErr := root.Lstat(path); statErr == nil && old.Mode().IsRegular() {
		mode &= old.Mode().Perm()
	}
	tmp := filepath.Join(dir, ".layers-"+rand.Text())
	file, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, err = file.Write(data)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return root.Rename(tmp, path)
}
