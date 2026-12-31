// Package download handles release artifacts shared by olares-cli and olaresd.
package download

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Source binds a completed file to the exact release URL. A version can be
// republished. Never store the URL itself, which may contain credentials.
type Source struct {
	Path string
	URL  string
}

func (s Source) fingerprint(file string) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x %x", sha256.Sum256([]byte(s.URL)), h.Sum(nil)), nil
}

// Matches also works on the installed copy of a staged executable.
func (s Source) Matches(file string) bool {
	stamp, err := os.ReadFile(s.Path + ".source")
	if err != nil || s.URL == "" {
		return false
	}
	got, err := s.fingerprint(file)
	return err == nil && got == string(stamp)
}

func (s Source) Record() error {
	stamp, err := s.fingerprint(s.Path)
	if err != nil {
		return err
	}
	return writeMetadata(s.Path+".source", []byte(stamp))
}

// Invalidate prevents reuse after the installer rejects the staged file.
func (s Source) Invalidate() {
	_ = os.Remove(s.Path + ".source")
}

func writeMetadata(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".download-meta-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
