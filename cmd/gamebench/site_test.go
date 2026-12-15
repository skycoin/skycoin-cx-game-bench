package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// readCounter counts the bytes read through it, so after tar.Reader.Next
// it holds the offset of the member's bytes, as websh's package tree has it.
type readCounter struct {
	r io.Reader
	n int64
}

func (c *readCounter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// TestDayPackagesAreDeskPackages checks that each day package is a package
// of the desk's format: its sha256 and size match the manifest, every file
// it lists and every program is in the archive under usr/lib/<name>, and a
// program's bytes sit at the offset the tree mount reads.
func TestDayPackagesAreDeskPackages(t *testing.T) {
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
	packages, games, err := dayPackagesWrite(runs, prompts, out)
	if err != nil {
		t.Fatal(err)
	}
	if len(packages) != 2 || packages[0].Version != "2026-12-16" || packages[0].Name != "gamebench-2026-12-16" {
		t.Fatalf("want the two days newest first, got %+v", packages)
	}
	if len(games) != len(sources) {
		t.Fatalf("got %d bench games, want %d", len(games), len(sources))
	}
	byName := map[string]Package{}
	for _, p := range packages {
		byName[p.Name] = p
	}
	for _, g := range games {
		p := byName[g.Package]
		member := p.Programs[g.Program]
		if member == "" {
			t.Fatalf("%s/%s: package %s has no program %q", g.Run, g.Name, g.Package, g.Program)
		}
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
		inflated, err := io.ReadAll(zr)
		if err != nil {
			t.Fatal(err)
		}
		counter := &readCounter{r: bytes.NewReader(inflated)}
		tr := tar.NewReader(counter)
		members := map[string]bool{}
		found := false
		for {
			h, err := tr.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			name := strings.TrimSuffix(h.Name, "/")
			members[name] = true
			if h.Typeflag != tar.TypeDir && !strings.HasPrefix(name, packageRoot(p.Name)+"/") {
				t.Fatalf("%s: file %s is outside %s", p.Archive, name, packageRoot(p.Name))
			}
			if name == member {
				found = true
				got := string(inflated[counter.n : counter.n+h.Size])
				if want := sources[g.Run+"/"+g.Name]; got != want {
					t.Fatalf("%s: the bytes at the offset read %q, want %q", member, got, want)
				}
			}
		}
		if !found {
			t.Fatalf("%s: no member %s", p.Archive, member)
		}
		for _, f := range p.Files {
			if !members[f] {
				t.Fatalf("%s: manifest file %s is not in the archive", p.Archive, f)
			}
		}
	}
}
