package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

// toolRun is the code tool command cx-agent calls as
// COMMAND -name check -input tool-input.json. check compiles
// /spiffs/game.cx with the cx of the page and prints the result.
func toolRun(args []string) error {
	flags := flag.NewFlagSet("tool", flag.ContinueOnError)
	var c compiler
	c.flagsAdd(flags)
	toolName := flags.String("name", "", "the tool the agent called")
	flags.String("input", "", "the file holding the tool input JSON, which check does not read")
	spiffs := flags.String("spiffs", "spiffs", "the agent's /spiffs folder")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := c.absolute(); err != nil {
		return err
	}
	if *toolName != "check" {
		fmt.Printf("Error: %s is not a tool of the game bench, call check\n", *toolName)
		return nil
	}
	dir, err := filepath.Abs(*spiffs)
	if err != nil {
		return err
	}
	status := c.gameCompile(dir)
	if status.Status == statusPass {
		fmt.Println("check 1 of 1, /spiffs/game.cx compiles with the cx of the page: PASS")
		return nil
	}
	_, _ = fmt.Fprintf(os.Stdout, "check 1 of 1, /spiffs/game.cx compiles with the cx of the page: FAIL\n%s\n", status.Detail)
	return nil
}
