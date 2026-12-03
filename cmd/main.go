package main

import (
	"fmt"
	"os"
	"os/exec"

	"frumentius/internal/tui"
)

func main() {
	pkgs, err := tui.Run()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
	if len(pkgs) == 0 {
		return
	}

	// dnf asks for confirmation itself, so nothing is installed without a "y".
	cmd := exec.Command("sudo", append([]string{"dnf", "install"}, pkgs...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		os.Exit(1)
	}
}
