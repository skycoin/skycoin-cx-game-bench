package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// compiler compiles a game with cx.wasm under Node, the cx the page runs,
// built with the cxfx tag so sys/gl and sys/glfw are there. -ast compiles
// the program and prints its tree instead of running it, so no window opens.
type compiler struct {
	node         string
	wasmExecNode string
	cxWasm       string
}

func (c *compiler) flagsAdd(flags *flag.FlagSet) {
	flags.StringVar(&c.node, "node", "node", "Node binary")
	flags.StringVar(&c.wasmExecNode, "wasm-exec-node", "build/wasm_exec_node.js", "wasm_exec_node.js of the Go that built cx.wasm, with wasm_exec.js beside it")
	flags.StringVar(&c.cxWasm, "cx-wasm", "build/cx.wasm", "cx.wasm built with the cxfx tag")
}

func (c *compiler) absolute() error {
	for _, p := range []*string{&c.wasmExecNode, &c.cxWasm} {
		a, err := filepath.Abs(*p)
		if err != nil {
			return err
		}
		*p = a
	}
	return nil
}

// compileTimeout bounds one compile; a program that never compiles is a fail.
const compileTimeout = 90 * time.Second

// gameEnable is the --enable of a game run, here and on the page.
const gameEnable = "--enable=graphics,clock,random"

// gameCompile compiles dir/game.cx. It returns pass or fail and the
// compiler's message.
func (c *compiler) gameCompile(dir string) CheckStatus {
	source, err := os.ReadFile(filepath.Join(dir, gameFileName))
	if err != nil {
		return CheckStatus{Status: statusFail, Detail: gameFileName + " is missing"}
	}
	if problem := gameSourceProblem(string(source)); problem != "" {
		return CheckStatus{Status: statusFail, Detail: problem}
	}
	ctx, cancel := context.WithTimeout(context.Background(), compileTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.node, c.wasmExecNode, c.cxWasm, gameEnable, "-ast", gameFileName)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stdout = nil
	cmd.Stderr = &stderr
	err = cmd.Run()
	message := strings.TrimSpace(stderr.String())
	if ctx.Err() != nil {
		return CheckStatus{Status: statusFail, Detail: "the compile ran longer than " + compileTimeout.String()}
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if message == "" {
			message = fmt.Sprintf("cx exited with status %d", exitErr.ExitCode())
		}
		return CheckStatus{Status: statusFail, Detail: textCut(message, 3000)}
	}
	if err != nil {
		return CheckStatus{Status: statusFail, Detail: "could not run the compiler: " + err.Error()}
	}
	return CheckStatus{Status: statusPass, Detail: textCut(message, 1000)}
}

// gameSourceProblem finds what the page cannot run before compiling: a game
// must open a window and give the page its frames with glfw.SwapBuffers.
func gameSourceProblem(source string) string {
	switch {
	case !strings.Contains(source, `"sys/glfw"`):
		return `game.cx does not import "sys/glfw", so it opens no window`
	case !strings.Contains(source, "glfw.SwapBuffers"):
		return "game.cx never calls glfw.SwapBuffers, so its loop would hold the page"
	}
	return ""
}

// textCut keeps the first limit bytes of s and says how many it left out.
func textCut(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return fmt.Sprintf("%s\n[%d more bytes not shown]", s[:limit], len(s)-limit)
}
