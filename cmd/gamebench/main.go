// Command gamebench runs the CX game bench: a coding agent asks a model to
// write a small CX game from each prompt in prompts/, and the game is
// compiled, played in a headless browser and published in a gallery.
//
//	gamebench run      runs cx-agent with one model on the prompts
//	gamebench tool     the check tool the agent calls while it works
//	gamebench build    compiles every game of a run with cx.wasm
//	gamebench test     plays every game of a run in headless Brave
//	gamebench site     writes the gallery from runs/
//	gamebench serve    serves the gallery to play locally
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		usagePrint()
		os.Exit(2)
	}
	commands := map[string]func([]string) error{
		"run":   benchRun,
		"tool":  toolRun,
		"build": buildRun,
		"test":  testRun,
		"site":  siteRun,
		"serve": serveRun,
	}
	command, found := commands[os.Args[1]]
	if !found {
		usagePrint()
		os.Exit(2)
	}
	if err := command(os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "gamebench "+os.Args[1]+":", err)
		os.Exit(1)
	}
}

func usagePrint() {
	fmt.Fprintln(os.Stderr, `usage: gamebench run|tool|build|test|site|serve [flags]
  run    run cx-agent with one model on the prompts and record runs/<date>-<model>/
  tool   the check tool cx-agent calls, compiles /spiffs/game.cx
  build  compile every game of a run folder and record the result
  test   play every game of a run folder in headless Brave, save screenshots
  site   write the gallery page, the day packages, their index and bench.json
  serve  serve the site to play the games locally
Run gamebench COMMAND -h for the flags of a command.`)
}
