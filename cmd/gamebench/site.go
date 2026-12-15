package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/0magnet/bottle"
)

// The gallery keeps four parts apart: the interpreter (cx.wasm, kept in the
// browser's cache by its sha256), the loader (loader.js), the launcher page
// (index.html, launcher.js) and the games. The games of one bench day are
// one tar.gz package that the loader mounts read-only at /games/<day> with
// bottle's proc.storeTreeMount, the tree mount the desk uses for packages.

// Manifest is games.json, what the launcher reads first.
type Manifest struct {
	Interpreter Interpreter  `json:"interpreter"`
	Packages    []DayPackage `json:"packages"`
}

// Interpreter is the cx.wasm every game runs on.
type Interpreter struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// DayPackage is the games of one bench day: the archive, its checksum and
// size, the tree bottle mounts, and each game in it.
type DayPackage struct {
	Day     string      `json:"day"`
	Archive string      `json:"archive"`
	SHA256  string      `json:"sha256"`
	Size    int64       `json:"size"`
	TarSize int64       `json:"tar_size"`
	Mount   string      `json:"mount"`
	Entries []TreeEntry `json:"entries"`
	Games   []Game      `json:"games"`
}

// TreeEntry is a member of a package's tar as proc.storeTreeMount takes it:
// its path, type (f or d), mode, size and the offset of its bytes. It is the
// packageTreeEntry of websh (shell/package.go).
type TreeEntry struct {
	Path    string `json:"p"`
	Type    string `json:"t"`
	Mode    uint32 `json:"m"`
	Size    int64  `json:"s,omitempty"`
	Offset  int64  `json:"o,omitempty"`
	MtimeMs int64  `json:"mt,omitempty"`
}

// Game is one cartridge: its name, the model that wrote it, the file in
// the mounted package, its size and sha256, and links to its files.
type Game struct {
	Name       string `json:"name"`
	Model      string `json:"model"`
	Run        string `json:"run"`
	Path       string `json:"path"`
	Size       int64  `json:"size"`
	SHA256     string `json:"sha256"`
	URL        string `json:"url"`
	Screenshot string `json:"screenshot,omitempty"`
	Trace      string `json:"trace,omitempty"`
	Prompt     string `json:"prompt"`
	Result     Result `json:"result"`
}

func siteRun(args []string) error {
	flags := flag.NewFlagSet("site", flag.ContinueOnError)
	runs := flags.String("runs", "runs", "the folder of the run folders")
	prompts := flags.String("prompts", "prompts", "the folder of the prompts")
	web := flags.String("web", "web", "the folder of the page files")
	interpreter := flags.String("interpreter", "build/cx.wasm", "cx.wasm built with the cxfx tag")
	wasmExec := flags.String("wasm-exec", "build/wasm_exec.js", "wasm_exec.js of the Go that built cx.wasm")
	out := flags.String("out", "_site", "the folder to write, emptied first")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := os.RemoveAll(*out); err != nil {
		return err
	}
	if err := os.CopyFS(*out, os.DirFS(*web)); err != nil {
		return err
	}
	scripts := map[string][]byte{"jsfs.js": bottle.JSFS(), "fsbridge.js": bottle.FSBridgeJS(), "proc.js": bottle.ProcJS()}
	for name, b := range scripts {
		if err := os.WriteFile(filepath.Join(*out, name), b, 0o644); err != nil {
			return err
		}
	}
	if err := fileCopy(*wasmExec, filepath.Join(*out, "wasm_exec.js")); err != nil {
		return err
	}
	var m Manifest
	interpreterBytes, err := os.ReadFile(*interpreter)
	if err != nil {
		return err
	}
	m.Interpreter = Interpreter{URL: "cx.wasm", SHA256: sha256Hex(interpreterBytes), Size: int64(len(interpreterBytes))}
	if err := os.WriteFile(filepath.Join(*out, "cx.wasm"), interpreterBytes, 0o644); err != nil {
		return err
	}
	m.Packages, err = dayPackagesWrite(*runs, *prompts, *out)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", " ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(*out, "games.json"), b, 0o644); err != nil {
		return err
	}
	games := 0
	for _, p := range m.Packages {
		games += len(p.Games)
	}
	fmt.Printf("%s: %d games in %d day packages\n", *out, games, len(m.Packages))
	return nil
}

// dayPackagesWrite groups the run folders by day, writes one package per
// day to out/packages/<day>.tar.gz and copies each game's files to
// out/runs/ for direct links.
func dayPackagesWrite(runs, prompts, out string) ([]DayPackage, error) {
	entries, err := os.ReadDir(runs)
	if err != nil {
		return nil, err
	}
	days := map[string][]string{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		day, _, err := runFolderSplit(e.Name())
		if err != nil {
			return nil, err
		}
		days[day] = append(days[day], e.Name())
	}
	var dayNames []string
	for day := range days {
		dayNames = append(dayNames, day)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(dayNames)))
	var packages []DayPackage
	for _, day := range dayNames {
		p, err := dayPackageWrite(runs, prompts, out, day, days[day])
		if err != nil {
			return nil, err
		}
		packages = append(packages, p)
	}
	return packages, nil
}

func dayPackageWrite(runs, prompts, out, day string, runNames []string) (DayPackage, error) {
	p := DayPackage{Day: day, Archive: "packages/" + day + ".tar.gz", Mount: "/games/" + day}
	mtime, err := time.Parse("2006-01-02", day)
	if err != nil {
		return p, err
	}
	var tarBytes bytes.Buffer
	counter := &byteCounter{w: &tarBytes}
	tw := tar.NewWriter(counter)
	dirsWritten := map[string]bool{}
	dirAdd := func(dir string) error {
		for _, d := range pathParents(dir) {
			if dirsWritten[d] {
				continue
			}
			dirsWritten[d] = true
			if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: d + "/", Mode: 0o755, ModTime: mtime, Format: tar.FormatPAX}); err != nil {
				return err
			}
			p.Entries = append(p.Entries, TreeEntry{Path: d, Type: "d", Mode: 0o755, MtimeMs: mtime.UnixMilli()})
		}
		return nil
	}
	sort.Strings(runNames)
	for _, runName := range runNames {
		_, model, _ := runFolderSplit(runName)
		dirs, err := gameFolders(filepath.Join(runs, runName))
		if err != nil {
			return p, err
		}
		for _, dir := range dirs {
			game, source, err := gameRead(dir, runName, model, prompts)
			if err != nil {
				return p, err
			}
			siteDir := filepath.Join(out, "runs", runName, game.Name)
			if err := os.MkdirAll(siteDir, 0o755); err != nil {
				return p, err
			}
			for _, name := range []string{gameFileName, resultFileName, traceFileName, screenshotFileName} {
				if fileExists(filepath.Join(dir, name)) {
					if err := fileCopy(filepath.Join(dir, name), filepath.Join(siteDir, name)); err != nil {
						return p, err
					}
				}
			}
			if source != nil {
				member := path.Join(modelFolderName(model), game.Name, gameFileName)
				if err := dirAdd(path.Dir(member)); err != nil {
					return p, err
				}
				if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: member, Mode: 0o644, Size: int64(len(source)), ModTime: mtime, Format: tar.FormatPAX}); err != nil {
					return p, err
				}
				p.Entries = append(p.Entries, TreeEntry{Path: member, Type: "f", Mode: 0o644, Size: int64(len(source)), Offset: counter.n, MtimeMs: mtime.UnixMilli()})
				if _, err := tw.Write(source); err != nil {
					return p, err
				}
				game.Path = p.Mount + "/" + member
			}
			p.Games = append(p.Games, game)
		}
	}
	if err := tw.Close(); err != nil {
		return p, err
	}
	p.TarSize = int64(tarBytes.Len())
	var gz bytes.Buffer
	zw, err := gzip.NewWriterLevel(&gz, gzip.BestCompression)
	if err != nil {
		return p, err
	}
	zw.ModTime = mtime
	if _, err := zw.Write(tarBytes.Bytes()); err != nil {
		return p, err
	}
	if err := zw.Close(); err != nil {
		return p, err
	}
	p.SHA256, p.Size = sha256Hex(gz.Bytes()), int64(gz.Len())
	if err := os.MkdirAll(filepath.Join(out, "packages"), 0o755); err != nil {
		return p, err
	}
	return p, os.WriteFile(filepath.Join(out, p.Archive), gz.Bytes(), 0o644)
}

// gameRead reads a game folder into a Game and returns the game's source,
// nil when it wrote no game.cx.
func gameRead(dir, runName, model, prompts string) (Game, []byte, error) {
	name := filepath.Base(dir)
	g := Game{Name: name, Model: model, Run: runName}
	r, err := resultRead(dir)
	if err != nil {
		return g, nil, fmt.Errorf("%s: %w", dir, err)
	}
	g.Result = r
	if prompt, err := os.ReadFile(filepath.Join(prompts, name+".txt")); err == nil {
		g.Prompt = strings.TrimSpace(string(prompt))
	}
	link := "runs/" + runName + "/" + name + "/"
	if fileExists(filepath.Join(dir, screenshotFileName)) {
		g.Screenshot = link + screenshotFileName
	}
	if fileExists(filepath.Join(dir, traceFileName)) {
		g.Trace = link + traceFileName
	}
	source, err := os.ReadFile(filepath.Join(dir, gameFileName))
	if errors.Is(err, os.ErrNotExist) {
		return g, nil, nil
	}
	if err != nil {
		return g, nil, err
	}
	g.URL, g.Size, g.SHA256 = link+gameFileName, int64(len(source)), sha256Hex(source)
	return g, source, nil
}

// pathParents is every folder of a slash path from the top down.
func pathParents(dir string) []string {
	var parents []string
	parts := strings.Split(dir, "/")
	for i := range parts {
		parents = append(parents, strings.Join(parts[:i+1], "/"))
	}
	return parents
}

// byteCounter counts the bytes written through it, so the offset of a tar
// member's bytes is known when its header has been written.
type byteCounter struct {
	w io.Writer
	n int64
}

func (c *byteCounter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func fileCopy(from, to string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, b, 0o644)
}
