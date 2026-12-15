// Command cx is the cx of skycoin-cx for the game bench page. Under js/wasm cx
// keeps a program's files on a ram disk unless --file-system says otherwise,
// so this one adds --file-system=os to a run that names no backing, and a
// program reads and writes the files of the page and the desk.
package main

import (
	"os"
	"strings"

	cx "github.com/skycoin/skycoin-cx/t11-cx-command-cx"
)

// subcommandNames are the commands of cx that take no --file-system before
// them. shell takes it after its name.
var subcommandNames = map[string]bool{
	"build": true, "completion": true, "cores": true, "env": true, "help": true, "version": true,
}

func main() {
	cx.Run(argumentsFileSystemOS(os.Args[1:]))
}

// argumentsFileSystemOS returns arguments with --file-system=os added where
// the run or the shell subcommand reads files and names no backing.
func argumentsFileSystemOS(arguments []string) []string {
	for _, argument := range arguments {
		if argument == "--" || strings.HasPrefix(argument, "++") {
			break
		}
		if strings.HasPrefix(strings.TrimLeft(argument, "-"), "file-system") && strings.HasPrefix(argument, "-") {
			return arguments
		}
	}
	if len(arguments) > 0 && subcommandNames[arguments[0]] {
		return arguments
	}
	if len(arguments) > 0 && arguments[0] == "shell" {
		return append([]string{"shell", "--file-system=os"}, arguments[1:]...)
	}
	return append([]string{"--file-system=os"}, arguments...)
}
