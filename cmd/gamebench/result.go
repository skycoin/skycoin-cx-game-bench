package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Result is result.json of one game: who made it, how the build and the
// test went, and what the model run cost.
type Result struct {
	Prompt         string      `json:"prompt"`
	Model          string      `json:"model"`
	Provider       string      `json:"provider,omitempty"`
	Agent          string      `json:"agent"`
	AgentVersion   string      `json:"agent_version,omitempty"`
	MaxReplyTokens int         `json:"max_reply_tokens,omitempty"`
	Date           string      `json:"date"`
	Build          CheckStatus `json:"build"`
	Test           CheckStatus `json:"test"`
	WallSeconds    float64     `json:"wall_seconds"`
	Rounds         int         `json:"rounds"`
	ToolCalls      int         `json:"tool_calls"`
	TokensIn       int64       `json:"tokens_in"`
	TokensOut      int64       `json:"tokens_out"`
	TokensCache    int64       `json:"tokens_cache_read"`
	TokensWrite    int64       `json:"tokens_cache_write"`
	CostUSD        float64     `json:"cost_usd"`
	AgentExit      int         `json:"agent_exit"`
	AgentReport    string      `json:"agent_report,omitempty"`
	Files          ResultFiles `json:"files"`
}

// CheckStatus is pass, fail or not-run, with what was seen.
type CheckStatus struct {
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
	Colors int    `json:"colors,omitempty"`
}

// ResultFiles names the files of a game folder.
type ResultFiles struct {
	Game       string `json:"game,omitempty"`
	Trace      string `json:"trace,omitempty"`
	Screenshot string `json:"screenshot,omitempty"`
}

const (
	statusPass   = "pass"
	statusFail   = "fail"
	statusNotRun = "not-run"

	gameFileName       = "game.cx"
	resultFileName     = "result.json"
	traceFileName      = "trace.tape.gz"
	screenshotFileName = "screenshot.png"
	modelReference     = "reference"
)

func resultRead(dir string) (Result, error) {
	var r Result
	b, err := os.ReadFile(filepath.Join(dir, resultFileName))
	if err != nil {
		return r, err
	}
	return r, json.Unmarshal(b, &r)
}

func resultWrite(dir string, r Result) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, resultFileName), append(b, '\n'), 0o644)
}

// runFolderSplit splits a run folder name, <date>-<model>, where the date
// is YYYY-MM-DD.
func runFolderSplit(name string) (date, model string, err error) {
	if len(name) < 12 || name[10] != '-' {
		return "", "", errors.New("run folder " + name + " is not <YYYY-MM-DD>-<model>")
	}
	return name[:10], name[11:], nil
}

// gameFolders lists the game folders of a run folder, those holding a
// game.cx or a result.json, sorted by name.
func gameFolders(run string) ([]string, error) {
	entries, err := os.ReadDir(run)
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(run, e.Name())
		if fileExists(filepath.Join(dir, gameFileName)) || fileExists(filepath.Join(dir, resultFileName)) {
			dirs = append(dirs, dir)
		}
	}
	sort.Strings(dirs)
	return dirs, nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist) && err == nil
}

// modelFolderName is a model name made safe for a folder name.
func modelFolderName(model string) string {
	return strings.NewReplacer("/", "-", ":", "-", " ", "-").Replace(model)
}
