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

// yamlStr ger en dubbelciterad YAML-sträng. JSON-strängar är giltig YAML,
// och encoding/json escapar dessutom < > & som \u-sekvenser.
func yamlStr(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func partiKort(kod string) string {
	if kod == "-" {
		return "partilös"
	}
	return kod
}

// Stubbar: bara front matter. title och description genereras ur datan så
// att varje sida får unik titel och beskrivning (jekyll-seo-tag läser dem).
func ledamotStub(l Ledamot) []byte {
	title := fmt.Sprintf("%s (%s) – röster och granskningar", l.Namn, partiKort(l.Parti))
	desc := fmt.Sprintf("Hur %s (%s) har röstat i riksdagen: ja, nej, avstår och frånvaro per riksmöte, och hur ofta i linje med partiet.", l.Namn, partiKort(l.Parti))
	if l.Valkrets != "" {
		desc = fmt.Sprintf("Hur %s (%s, %s) har röstat i riksdagen: ja, nej, avstår och frånvaro per riksmöte, och hur ofta i linje med partiet.", l.Namn, partiKort(l.Parti), l.Valkrets)
	}
	return []byte(fmt.Sprintf("---\nledamot_id: \"%s\"\ntitle: %s\ndescription: %s\nseo:\n  name: %s\npermalink: /ledamot/%s/\n---\n",
		l.ID, yamlStr(title), yamlStr(desc), yamlStr(l.Namn), l.Slug))
}

func partiStub(p Parti) []byte {
	title := fmt.Sprintf("%s – röster och ledamöter", p.Namn)
	desc := fmt.Sprintf("Hur %s röstar i riksdagen: ledamöter, röstfördelning, sammanhållning och frånvaro per riksmöte.", p.Namn)
	if p.Kod != "-" {
		title = fmt.Sprintf("%s (%s) – röster och ledamöter", p.Namn, p.Kod)
		desc = fmt.Sprintf("Hur %s (%s) röstar i riksdagen: ledamöter, röstfördelning, sammanhållning och frånvaro per riksmöte.", p.Namn, p.Kod)
	}
	return []byte(fmt.Sprintf("---\nparti_kod: \"%s\"\ntitle: %s\ndescription: %s\nseo:\n  name: %s\npermalink: /parti/%s/\n---\n",
		p.Kod, yamlStr(title), yamlStr(desc), yamlStr(p.Namn), p.Slug))
}
