package main

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// TestDayPackageEntriesPointAtTheGames checks that each file entry of a day
// package names the offset and size of its bytes in the inflated tar, which
// is all proc.storeTreeMount reads, and that the sha256 matches.
func TestDayPackageEntriesPointAtTheGames(t *testing.T) {
	root := t.TempDir()
	runs, prompts, out := filepath.Join(root, "runs"), filepath.Join(root, "prompts"), filepath.Join(root, "out")
	sources := map[string]string{
		"2026-12-15-reference/0001-one":  "package main\n// one\n",
		"2026-12-15-some-model/0001-one": "package main\n// a longer game than the first one\n",
		"2026-12-16-reference/0002-two":  "package main\n// two\n",
	}
	for dir, source := range sources {
		full := filepath.Join(runs, dir)
		if err := os.MkdirAll(full, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(full, gameFileName), []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := resultWrite(full, Result{Prompt: filepath.Base(dir)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(prompts, 0o755); err != nil {
		t.Fatal(err)
	}
	packages, err := dayPackagesWrite(runs, prompts, out)
	if err != nil {
		t.Fatal(err)
	}
	if len(packages) != 2 || packages[0].Day != "2026-12-16" {
		t.Fatalf("want the two days newest first, got %+v", packages)
	}
	files := 0
	for _, p := range packages {
		archive, err := os.ReadFile(filepath.Join(out, p.Archive))
		if err != nil {
			t.Fatal(err)
		}
		if sha256Hex(archive) != p.SHA256 || int64(len(archive)) != p.Size {
			t.Fatalf("%s: sha256 or size differs from the manifest", p.Archive)
		}
		zr, err := gzip.NewReader(bytes.NewReader(archive))
		if err != nil {
			t.Fatal(err)
		}
		tar, err := io.ReadAll(zr)
		if err != nil {
			t.Fatal(err)
		}
		if int64(len(tar)) != p.TarSize {
			t.Fatalf("%s: tar is %d bytes, manifest says %d", p.Archive, len(tar), p.TarSize)
		}
		for _, g := range p.Games {
			var entry *TreeEntry
			for i := range p.Entries {
				if p.Mount+"/"+p.Entries[i].Path == g.Path {
					entry = &p.Entries[i]
				}
			}
			if entry == nil {
				t.Fatalf("%s has no tree entry", g.Path)
			}
			got := string(tar[entry.Offset : entry.Offset+entry.Size])
			if want := sources[g.Run+"/"+g.Name]; got != want {
				t.Fatalf("%s: the entry reads %q, want %q", g.Path, got, want)
			}
			if g.SHA256 != sha256Hex([]byte(got)) {
				t.Fatalf("%s: sha256 differs", g.Path)
			}
			files++
		}
	}
	if files != len(sources) {
		t.Fatalf("checked %d games, want %d", files, len(sources))
	}
}
