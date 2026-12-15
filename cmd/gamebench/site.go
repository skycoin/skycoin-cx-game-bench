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
// (index.html, launcher.js) and the games. Games come in packages of the
// desk's package format, so the desk and other pages install them the same
// way. The format is described under "Package format" in README.md.

// Index is games.json, the package index: the interpreter every game runs
// on and the manifest of each package. It holds nothing about the bench.
type Index struct {
	Interpreter Interpreter `json:"interpreter"`
	Packages    []Package   `json:"packages"`
}

// Interpreter is the cx.wasm every program of the index runs on, and the
// arguments that go before the program's path.
type Interpreter struct {
	URL    string   `json:"url"`
	SHA256 string   `json:"sha256"`
	Size   int64    `json:"size"`
	Args   []string `json:"args"`
}

// Package is the manifest of the desk's package installer
// (packageManifest in websh shell/package.go): name, version, the archive
// URL relative to the index, its sha256 and size, the programs (command
// name to the path of its .cx in the archive) and every file in it.
type Package struct {
	Name     string            `json:"name"`
	Version  string            `json:"version"`
	Archive  string            `json:"archive"`
	SHA256   string            `json:"sha256"`
	Size     int64             `json:"size"`
	Programs map[string]string `json:"programs"`
	Files    []string          `json:"files"`
}

// BenchGame is one game in bench.json, which only the gallery of the bench
// reads: where the game came from and how it did. Program is empty when
// the model wrote no game.
type BenchGame struct {
	Run        string `json:"run"`
	Model      string `json:"model"`
	Name       string `json:"name"`
	Package    string `json:"package"`
	Program    string `json:"program,omitempty"`
	Prompt     string `json:"prompt"`
	Source     string `json:"source,omitempty"`
	Screenshot string `json:"screenshot,omitempty"`
	Trace      string `json:"trace,omitempty"`
	Result     Result `json:"result"`
}

// gameArgs are the cx flags every game gets, as the check tool and the
// browser test run it.
var gameArgs = []string{gameEnable}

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
	var index Index
	interpreterBytes, err := os.ReadFile(*interpreter)
	if err != nil {
		return err
	}
	index.Interpreter = Interpreter{URL: "cx.wasm", SHA256: sha256Hex(interpreterBytes), Size: int64(len(interpreterBytes)), Args: gameArgs}
	if err := os.WriteFile(filepath.Join(*out, "cx.wasm"), interpreterBytes, 0o644); err != nil {
		return err
	}
	var games []BenchGame
	index.Packages, games, err = dayPackagesWrite(*runs, *prompts, *out)
	if err != nil {
		return err
	}
	if err := jsonWrite(filepath.Join(*out, "games.json"), index); err != nil {
		return err
	}
	if err := jsonWrite(filepath.Join(*out, "bench.json"), games); err != nil {
		return err
	}
	fmt.Printf("%s: %d games in %d packages\n", *out, len(games), len(index.Packages))
	return nil
}

func jsonWrite(file string, v any) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(file, b, 0o644)
}

// dayPackagesWrite groups the run folders by day, writes one package per
// day to out/packages/ and copies each game's files to out/runs/ for direct
// links. It returns the packages newest first and the bench entries.
func dayPackagesWrite(runs, prompts, out string) ([]Package, []BenchGame, error) {
	entries, err := os.ReadDir(runs)
	if err != nil {
		return nil, nil, err
	}
	days := map[string][]string{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		day, _, err := runFolderSplit(e.Name())
		if err != nil {
			return nil, nil, err
		}
		days[day] = append(days[day], e.Name())
	}
	var dayNames []string
	for day := range days {
		dayNames = append(dayNames, day)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(dayNames)))
	var packages []Package
	var games []BenchGame
	for _, day := range dayNames {
		p, g, err := dayPackageWrite(runs, prompts, out, day, days[day])
		if err != nil {
			return nil, nil, err
		}
		packages = append(packages, p)
		games = append(games, g...)
	}
	return packages, games, nil
}

// dayPackageName is the package of a bench day.
func dayPackageName(day string) string { return "gamebench-" + day }

// packageRoot is where a package's tree lives in its archive and where the
// desk mounts it, as websh's packageRoot has it.
func packageRoot(name string) string { return "usr/lib/" + name }

// dayPackageWrite writes the games of one day as a package. Its tree is
// usr/lib/gamebench-<day>/<model>/<game>/game.cx and each game is a
// program named <model>-<game>.
func dayPackageWrite(runs, prompts, out, day string, runNames []string) (Package, []BenchGame, error) {
	name := dayPackageName(day)
	p := Package{Name: name, Version: day, Archive: "packages/" + name + ".tar.gz", Programs: map[string]string{}}
	var games []BenchGame
	mtime, err := time.Parse("2006-01-02", day)
	if err != nil {
		return p, nil, err
	}
	root := packageRoot(name)
	var tarBytes bytes.Buffer
	tw := tar.NewWriter(&tarBytes)
	dirsWritten := map[string]bool{}
	dirAdd := func(dir string) error {
		for _, d := range pathParents(dir) {
			if dirsWritten[d] {
				continue
			}
			dirsWritten[d] = true
			if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: d + "/", Mode: 0o755, ModTime: mtime, Format: tar.FormatUSTAR}); err != nil {
				return err
			}
		}
		return nil
	}
	if err := dirAdd(root); err != nil {
		return p, nil, err
	}
	sort.Strings(runNames)
	for _, runName := range runNames {
		_, model, _ := runFolderSplit(runName)
		dirs, err := gameFolders(filepath.Join(runs, runName))
		if err != nil {
			return p, nil, err
		}
		for _, dir := range dirs {
			game, source, err := gameRead(dir, runName, model, prompts)
			if err != nil {
				return p, nil, err
			}
			game.Package = name
			siteDir := filepath.Join(out, "runs", runName, game.Name)
			if err := os.MkdirAll(siteDir, 0o755); err != nil {
				return p, nil, err
			}
			for _, file := range []string{gameFileName, resultFileName, traceFileName, screenshotFileName} {
				if fileExists(filepath.Join(dir, file)) {
					if err := fileCopy(filepath.Join(dir, file), filepath.Join(siteDir, file)); err != nil {
						return p, nil, err
					}
				}
			}
			if source != nil {
				member := path.Join(root, modelFolderName(model), game.Name, gameFileName)
				if err := dirAdd(path.Dir(member)); err != nil {
					return p, nil, err
				}
				if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: member, Mode: 0o644, Size: int64(len(source)), ModTime: mtime, Format: tar.FormatUSTAR}); err != nil {
					return p, nil, err
				}
				if _, err := tw.Write(source); err != nil {
					return p, nil, err
				}
				game.Program = modelFolderName(model) + "-" + game.Name
				p.Programs[game.Program] = member
				p.Files = append(p.Files, member)
			}
			games = append(games, game)
		}
	}
	if err := tw.Close(); err != nil {
		return p, nil, err
	}
	var gz bytes.Buffer
	zw, err := gzip.NewWriterLevel(&gz, gzip.BestCompression)
	if err != nil {
		return p, nil, err
	}
	zw.ModTime = mtime
	if _, err := zw.Write(tarBytes.Bytes()); err != nil {
		return p, nil, err
	}
	if err := zw.Close(); err != nil {
		return p, nil, err
	}
	p.SHA256, p.Size = sha256Hex(gz.Bytes()), int64(gz.Len())
	if err := os.MkdirAll(filepath.Join(out, "packages"), 0o755); err != nil {
		return p, nil, err
	}
	return p, games, os.WriteFile(filepath.Join(out, p.Archive), gz.Bytes(), 0o644)
}

// gameRead reads a game folder into a BenchGame and returns the game's
// source, nil when it holds no game.cx.
func gameRead(dir, runName, model, prompts string) (BenchGame, []byte, error) {
	name := filepath.Base(dir)
	g := BenchGame{Name: name, Model: model, Run: runName}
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
	g.Source = link + gameFileName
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
