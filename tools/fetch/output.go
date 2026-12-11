package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// marshalStable ger deterministisk JSON: struct-fält i fast ordning,
// map-nycklar sorterade (encoding/json), indrag och avslutande radbrytning.
func marshalStable(v any) ([]byte, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// writeIfChanged skriver atomiskt och bara om innehållet ändrats,
// så att en körning utan ny data inte rör några filer alls.
func writeIfChanged(path string, data []byte) (bool, error) {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".fetch-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return false, err
	}
	return true, os.Rename(tmp.Name(), path)
}

func readJSON(path string, v any) (bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	return true, nil
}

// removeStale tar bort .json-filer i dir som inte finns i keep.
func removeStale(dir string, keep map[string]bool) (int, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") || keep[e.Name()] {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// Stubbar: bara front matter. Värdena är redan validerade (siffror,
// partikoder ur tabellen, slugs av a–z0–9-), så ingen YAML-escaping behövs.
func ledamotStub(l Ledamot) []byte {
	return []byte(fmt.Sprintf("---\nledamot_id: \"%s\"\npermalink: /ledamot/%s/\n---\n", l.ID, l.Slug))
}

func partiStub(p Parti) []byte {
	return []byte(fmt.Sprintf("---\nparti_kod: \"%s\"\npermalink: /parti/%s/\n---\n", p.Kod, p.Slug))
}
