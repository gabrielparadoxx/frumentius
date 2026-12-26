package main

import (
	"fmt"
	"io"
	"os"
	"runtime/debug"

	"frumentius/internal/tui"
)

// version is set when a release is built:
//
//	go build -ldflags "-X main.version=v0.1.0" -o frumentius ./cmd
var version string

const usage = `frumentius: one screen for all the package managers on your Fedora system

usage: frumentius

  -h, --help      show this
  -v, --version   show the version

Press f1 inside for every key.
`

func main() {
	if len(os.Args) > 1 {
		os.Exit(flags(os.Args[1:], os.Stdout, os.Stderr))
	}
	if err := tui.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

// flags answers the command line options and returns the exit code.
func flags(args []string, out, errOut io.Writer) int {
	if len(args) == 1 {
		switch args[0] {
		case "-h", "--help":
			fmt.Fprint(out, usage)
			return 0
		case "-v", "--version":
			fmt.Fprintln(out, "frumentius", currentVersion())
			return 0
		}
	}
	fmt.Fprintf(errOut, "frumentius takes no arguments, got %q\n\n%s", args, usage)
	return 2
}

// currentVersion is version, or for a plain go build what git says.
func currentVersion() string {
	if version != "" {
		return version
	}
	if b, ok := debug.ReadBuildInfo(); ok && b.Main.Version != "" {
		return b.Main.Version
	}
	return "(devel)"
}
