// Package dnf provides the dnf package manager functionalites
package dnf

import (
	"fmt"
	"os/exec"
)

// Info returns the package's summary followed by `dnf info`. Only stdout is
// kept: dnf writes its repository loading, progress bars and key import
// prompts to stderr, and those are not package info.
func Info(query string) (string, error) {
	hcmd := exec.Command(
		"dnf",
		"-q",
		"repoquery",
		query,
		"--queryformat",
		"%{summary}\n",
	)

	head, err := hcmd.Output()
	if err != nil {
		return "", err
	}

	cmd := exec.Command(
		"dnf",
		"info",
		query,
	)

	output, err := cmd.Output()
	if err != nil {
		return "", err
	}

	//return string(head,output), nil
	return fmt.Sprintf("%s\n%s", string(head), string(output)), nil
}
