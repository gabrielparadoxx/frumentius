// Package dnf provides the dnf package manager functionalites
package dnf

import (
	"fmt"
	"os/exec"
)

func Info(query string) (string, error) {
	hcmd := exec.Command(
		"dnf",
		"-q",
		"repoquery",
		query,
		"--queryformat",
		"%{summary}\n",
	)

	head, err := hcmd.CombinedOutput()
	if err != nil {
		return "\n\n" + ` 	???`, err
	}

	cmd := exec.Command(
		"dnf",
		"info",
		query,
	)

	output, err := cmd.CombinedOutput()
	if err != nil {
		return "\n\n\n" + ` 	/\_/\
		   ( o.o )    ?
 	> ^ <`, err
	}

	//return string(head,output), nil
	return fmt.Sprintf("%s\n%s", string(head), string(output)), nil
}
