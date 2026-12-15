package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	agenttrace "github.com/skycoin/skycoin-cx-agents/agenttrace-go"
	modelbackend "github.com/skycoin/skycoin-cx-agents/modelbackend-go"
)

// benchSettings are the flags of gamebench run.
type benchSettings struct {
	compiler
	model, provider, upstream     string
	apiKeyFile, apiKeyEnv         string
	prompts, guide, runs, date    string
	only                          string
	cx, backendstore, agentFolder string
	listen                        string
	maxCostUSD                    float64
	maxReplyTokens                int
	agentTimeout                  time.Duration
}

// agentModule is the Go module of cx-agent and backendstore.
const agentModule = "github.com/skycoin/skycoin-cx-agents"

// benchRun runs cx-agent with one model on every prompt. The agent sends
// its requests to backendstore serve, which alone holds the API key, and
// may call check, which compiles /spiffs/game.cx with cx.wasm. Each game
// goes to runs/<date>-<model>/<prompt>/: game.cx, the compressed agent
// tape, and result.json with the build status and the cost.
func benchRun(args []string) error {
	var s benchSettings
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	s.flagsAdd(flags)
	flags.StringVar(&s.model, "model", "", "the model every request goes to, for example claude-haiku-5-5")
	flags.StringVar(&s.provider, "provider", "anthropic", "the API of -upstream: anthropic, openai or openrouter, see backendstore serve")
	flags.StringVar(&s.upstream, "upstream", "https://api.anthropic.com/v1/messages", "the model API URL")
	flags.StringVar(&s.apiKeyFile, "api-key-file", "", "a file holding the API key, handed only to backendstore serve")
	flags.StringVar(&s.apiKeyEnv, "api-key-env", "", "the variable backendstore serve reads the key from, default ANTHROPIC_API_KEY, or OPENROUTER_API_KEY with -provider openrouter")
	flags.StringVar(&s.prompts, "prompts", "prompts", "the folder of NNNN-name.txt prompts")
	flags.StringVar(&s.guide, "guide", "bench/game-guide.txt", "the CX guide that goes before every prompt")
	flags.StringVar(&s.runs, "runs", "runs", "the folder of the run folders")
	flags.StringVar(&s.date, "date", time.Now().UTC().Format("2006-01-02"), "the bench day, the first part of the run folder")
	flags.StringVar(&s.only, "games", "", "comma separated prompts to run, such as 0001-scary-bowling, default all")
	flags.StringVar(&s.cx, "cx", "build/cx", "native cx that runs cx-agent")
	flags.StringVar(&s.backendstore, "backendstore", "build/backendstore", "backendstore of skycoin-cx-agents")
	flags.StringVar(&s.agentFolder, "agent", "", "the t0-cx-agent-cx folder, default the one of the skycoin-cx-agents module go.mod pins")
	flags.StringVar(&s.listen, "listen", "127.0.0.1:0", "the loopback address of backendstore serve")
	flags.Float64Var(&s.maxCostUSD, "max-cost-usd", 3, "stop before the next prompt once the run has cost more than this, 0 for no limit")
	flags.IntVar(&s.maxReplyTokens, "max-reply-tokens", 64000, "max_tokens of every model request")
	flags.DurationVar(&s.agentTimeout, "agent-timeout", 20*time.Minute, "the longest one prompt may run")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if s.model == "" {
		return errors.New("-model is required")
	}
	if s.apiKeyEnv == "" {
		s.apiKeyEnv = "ANTHROPIC_API_KEY"
		if s.provider == modelbackend.ProviderOpenRouter {
			s.apiKeyEnv = "OPENROUTER_API_KEY"
		}
	}
	if err := s.absolute(); err != nil {
		return err
	}
	for _, p := range []*string{&s.cx, &s.backendstore} {
		a, err := filepath.Abs(*p)
		if err != nil {
			return err
		}
		*p = a
	}
	if s.agentFolder == "" {
		out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", agentModule).Output()
		if err != nil {
			return fmt.Errorf("finding %s: %w; pass -agent", agentModule, err)
		}
		s.agentFolder = filepath.Join(strings.TrimSpace(string(out)), "t0-cx-agent-cx")
	}
	apiKey := os.Getenv(s.apiKeyEnv)
	if s.apiKeyFile != "" {
		b, err := os.ReadFile(s.apiKeyFile)
		if err != nil {
			return err
		}
		apiKey = strings.TrimSpace(string(b))
	}
	if apiKey == "" {
		return fmt.Errorf("no API key: pass -api-key-file or set %s", s.apiKeyEnv)
	}
	if s.provider == modelbackend.ProviderOpenRouter {
		if err := modelbackend.PricesOpenRouterLoad(modelbackend.OpenRouterModelsURL); err != nil {
			return err
		}
	}
	if _, found := modelbackend.PriceFind(s.model); !found && s.maxCostUSD > 0 {
		return fmt.Errorf("model %q has no price, so -max-cost-usd cannot be kept; pass -max-cost-usd 0", s.model)
	}
	guide, err := os.ReadFile(s.guide)
	if err != nil {
		return err
	}
	promptFiles, err := filepath.Glob(filepath.Join(s.prompts, "[0-9][0-9][0-9][0-9]-*.txt"))
	if err != nil {
		return err
	}
	sort.Strings(promptFiles)
	runFolder := filepath.Join(s.runs, s.date+"-"+modelFolderName(s.model))
	total := 0.0
	for _, promptFile := range promptFiles {
		name := strings.TrimSuffix(filepath.Base(promptFile), ".txt")
		if s.only != "" && !strings.Contains(","+s.only+",", ","+name+",") {
			continue
		}
		if s.maxCostUSD > 0 && total > s.maxCostUSD {
			fmt.Printf("stopped before %s: the run cost $%.4f, over -max-cost-usd %g\n", name, total, s.maxCostUSD)
			break
		}
		prompt, err := os.ReadFile(promptFile)
		if err != nil {
			return err
		}
		dir := filepath.Join(runFolder, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		r, err := s.promptRun(name, string(guide), strings.TrimSpace(string(prompt)), apiKey, dir)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		total += r.CostUSD
		fmt.Printf("%s %s: build %s, %d rounds, %.0f s, $%.4f, $%.4f in all\n", s.model, name, r.Build.Status, r.Rounds, r.WallSeconds, r.CostUSD, total)
	}
	fmt.Println("results in", runFolder)
	return nil
}

// taskText is the one message cx-agent gets: the guide, then the prompt.
func taskText(guide, prompt string) string {
	return strings.TrimSpace(guide) + "\n\nTHE GAME TO MAKE:\n" + prompt + "\n\nWrite the whole game to /spiffs/game.cx. Call check after you write it and fix every error it reports until it passes. Then end your turn with two or three sentences on how to play."
}

func (s *benchSettings) promptRun(name, guide, prompt, apiKey, dir string) (Result, error) {
	r := Result{Prompt: name, Model: s.model, Provider: s.provider, Agent: "cx-agent", AgentVersion: agentModuleVersion(), Date: s.date, MaxReplyTokens: s.maxReplyTokens, Test: CheckStatus{Status: statusNotRun}}
	work, err := os.MkdirTemp("", "gamebench-")
	if err != nil {
		return r, err
	}
	defer func() { _ = os.RemoveAll(work) }()
	if err := os.Mkdir(filepath.Join(work, "spiffs"), 0o755); err != nil {
		return r, err
	}
	serve, err := s.serveStart(work, apiKey)
	if err != nil {
		return r, err
	}
	self, err := os.Executable()
	if err != nil {
		return r, err
	}
	toolCommand := strings.Join([]string{self, "tool", "-node", s.node, "-wasm-exec-node", s.wasmExecNode, "-cx-wasm", s.cxWasm, "-spiffs", "spiffs"}, " ")
	if strings.ContainsAny(toolCommand, "\t\n'\"") {
		serve.stop()
		return r, errors.New("the check tool cannot run from a path with a quote or a tab")
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.agentTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.cx, "--enable=file,net,osproc,clock", s.agentFolder,
		"++host-calls=record", "++recording-file=tape.txt", "++task="+taskText(guide, prompt), "++transcript-file=output.txt",
		"++host-client-command="+s.backendstore, "++model-backend-url="+serve.url, "++round-timings-file=metrics.txt",
		"++code-tools-enabled=check", "++code-tool-command="+toolCommand)
	cmd.Dir = work
	cmd.Env = environmentWithoutKeys()
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	start := time.Now()
	runErr := cmd.Run()
	r.WallSeconds = time.Since(start).Seconds()
	serve.stop()
	var exitErr *exec.ExitError
	switch {
	case errors.As(runErr, &exitErr):
		r.AgentExit = exitErr.ExitCode()
	case runErr != nil:
		return r, fmt.Errorf("cx-agent: %w", runErr)
	}
	if ctx.Err() != nil {
		r.AgentExit = -1
		r.AgentReport = "stopped after " + s.agentTimeout.String()
	}
	report := strings.TrimSpace(stdout.String())
	if report == "" {
		report = strings.TrimSpace(stderr.String())
	}
	if r.AgentReport == "" {
		r.AgentReport = textCut(report, 2000)
	}
	tape, err := os.ReadFile(filepath.Join(work, "tape.txt"))
	if err != nil {
		return r, fmt.Errorf("cx-agent wrote no tape, exit %d: %s", r.AgentExit, textCut(stderr.String(), 2000))
	}
	tapeUsageAdd(&r, tape)
	if err := gzipWrite(filepath.Join(dir, traceFileName), tape); err != nil {
		return r, err
	}
	r.Files.Trace = traceFileName
	_ = os.Remove(filepath.Join(dir, gameFileName))
	if source, err := os.ReadFile(filepath.Join(work, "spiffs", gameFileName)); err == nil {
		if err := os.WriteFile(filepath.Join(dir, gameFileName), source, 0o644); err != nil {
			return r, err
		}
		r.Files.Game = gameFileName
	}
	r.Build = s.gameCompile(dir)
	return r, resultWrite(dir, r)
}

// tapeUsageAdd counts the model rounds and tool calls of a tape and prices
// the tokens of each reply by the model it names.
func tapeUsageAdd(r *Result, tape []byte) {
	for _, line := range strings.Split(string(tape), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 3 {
			continue
		}
		switch fields[0] {
		case "net-request":
			r.Rounds++
		case "net-reply":
			body := []byte(agenttrace.TapeUnescape(fields[2]))
			var reply struct {
				Content []struct {
					Type string `json:"type"`
				} `json:"content"`
			}
			if json.Unmarshal(body, &reply) == nil {
				for _, block := range reply.Content {
					if block.Type == "tool_use" {
						r.ToolCalls++
					}
				}
			}
			usage, model, found := modelbackend.UsageRead(body)
			if !found {
				continue
			}
			r.TokensIn += usage.TokensIn
			r.TokensOut += usage.TokensOut
			r.TokensCache += usage.TokensCacheRead
			r.TokensWrite += usage.TokensCacheWrite
			if model == "" {
				model = r.Model
			}
			if price, found := modelbackend.PriceFind(model); found {
				r.CostUSD += modelbackend.CostUSD(price, usage)
			} else if price, found := modelbackend.PriceFind(r.Model); found {
				r.CostUSD += modelbackend.CostUSD(price, usage)
			}
		}
	}
}

// agentModuleVersion is the version of skycoin-cx-agents built in.
func agentModuleVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, d := range info.Deps {
		if d.Path == agentModule {
			return d.Version
		}
	}
	return ""
}

// environmentWithoutKeys is this process's environment without any
// variable that holds a key, for cx-agent and the check tool.
func environmentWithoutKeys() []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.Contains(name, "API_KEY") || strings.Contains(name, "TOKEN") {
			continue
		}
		env = append(env, kv)
	}
	return env
}

type serveProcess struct {
	cmd          *exec.Cmd
	url          string
	backendstore string
}

// serveStart starts backendstore serve in work, with the key in its
// environment only, and waits for the address it listens on.
func (s *benchSettings) serveStart(work, apiKey string) (*serveProcess, error) {
	args := []string{"serve", "-provider", s.provider, "-model", s.model, "-listen", s.listen, "-upstream", s.upstream,
		"-api-key-env", s.apiKeyEnv, "-memo=false", "-address-file", "serve.url"}
	if s.maxReplyTokens > 0 {
		args = append(args, "-max-tokens", fmt.Sprint(s.maxReplyTokens))
	}
	cmd := exec.Command(s.backendstore, args...)
	cmd.Dir = work
	cmd.Env = append(environmentWithoutKeys(), s.apiKeyEnv+"="+apiKey)
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if address, err := os.ReadFile(filepath.Join(work, "serve.url")); err == nil && len(address) > 0 {
			return &serveProcess{cmd: cmd, url: strings.TrimSpace(string(address)), backendstore: s.backendstore}, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	return nil, errors.New("backendstore serve did not start")
}

func (p *serveProcess) stop() {
	if err := exec.Command(p.backendstore, "stop", "-url", p.url).Run(); err != nil {
		_ = p.cmd.Process.Kill()
	}
	_ = p.cmd.Wait()
}

func gzipWrite(path string, b []byte) error {
	var out bytes.Buffer
	zw, err := gzip.NewWriterLevel(&out, gzip.BestCompression)
	if err != nil {
		return err
	}
	if _, err := zw.Write(b); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return os.WriteFile(path, out.Bytes(), 0o644)
}
