package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestGuideExampleCompiles compiles the example program of the guide every
// model reads, with the cx.wasm of the page. It needs make tools and Node.
func TestGuideExampleCompiles(t *testing.T) {
	c := compiler{node: "node", wasmExecNode: "../../build/wasm_exec_node.js", cxWasm: "../../build/cx.wasm"}
	if _, err := exec.LookPath(c.node); err != nil || !fileExists(c.cxWasm) || !fileExists(c.wasmExecNode) {
		t.Skip("needs node and make tools")
	}
	if err := c.absolute(); err != nil {
		t.Fatal(err)
	}
	guide, err := os.ReadFile("../../bench/game-guide.txt")
	if err != nil {
		t.Fatal(err)
	}
	text := string(guide)
	start := strings.Index(text, "\npackage main\n") + 1
	end := strings.Index(text, "\n- The loop must")
	if start < 1 || end < start {
		t.Fatal("the guide holds no example program")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, gameFileName), []byte(text[start:end]), 0o644); err != nil {
		t.Fatal(err)
	}
	if status := c.gameCompile(dir); status.Status != statusPass {
		t.Fatalf("the example of the guide does not compile:\n%s", status.Detail)
	}
}
