package main

import (
	"errors"
	"flag"
	"fmt"
	"path/filepath"
)

// buildRun compiles every game of a run folder and writes the build status
// into its result.json. A game without result.json gets one, which is how
// the hand-written reference games of a run named <date>-reference get
// theirs.
func buildRun(args []string) error {
	flags := flag.NewFlagSet("build", flag.ContinueOnError)
	var c compiler
	c.flagsAdd(flags)
	run := flags.String("run", "", "the run folder, runs/<date>-<model>")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *run == "" {
		return errors.New("-run is required")
	}
	if err := c.absolute(); err != nil {
		return err
	}
	date, model, err := runFolderSplit(filepath.Base(filepath.Clean(*run)))
	if err != nil {
		return err
	}
	dirs, err := gameFolders(*run)
	if err != nil {
		return err
	}
	failed := 0
	for _, dir := range dirs {
		r, err := resultRead(dir)
		if err != nil {
			r = Result{Prompt: filepath.Base(dir), Model: model, Agent: "none", Date: date, Test: CheckStatus{Status: statusNotRun}}
			if model != modelReference {
				r.Agent = "unknown"
			}
		}
		r.Build = c.gameCompile(dir)
		if fileExists(filepath.Join(dir, gameFileName)) {
			r.Files.Game = gameFileName
		}
		if r.Build.Status != statusPass {
			failed++
		}
		fmt.Printf("%s %s: build %s\n", filepath.Base(*run), filepath.Base(dir), r.Build.Status)
		if err := resultWrite(dir, r); err != nil {
			return err
		}
	}
	fmt.Printf("%d of %d games compile\n", len(dirs)-failed, len(dirs))
	return nil
}
