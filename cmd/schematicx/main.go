// Command schematicx runs factories of agents over GitHub work items.
package main

import (
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
)

const usage = `usage: schematicx <command> [arguments]

commands:
  check [<folder>]   read a definition folder, or every folder under examples/
`

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, logger))
}

func run(args []string, stdout, stderr io.Writer, logger *slog.Logger) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "check":
		flags := flag.NewFlagSet("check", flag.ContinueOnError)
		flags.SetOutput(stderr)
		flags.Usage = func() { fmt.Fprint(stderr, usage) }
		if err := flags.Parse(args[1:]); err != nil || flags.NArg() > 1 {
			if err == nil {
				fmt.Fprint(stderr, usage)
			}
			return 2
		}
		return check(flags.Args(), stdout, stderr, logger)
	default:
		fmt.Fprint(stderr, usage)
		return 2
	}
}
