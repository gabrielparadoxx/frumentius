package dnf

import (
	"strings"
	"os/exec"
	//"frumentius/internal/tui"

)

func Search(query string) ([]string,error) {

	cmd := exec.Command(
		"dnf",
		"-q",
		"repoquery",
		query+"*",
		"%{name}.%{arch}",
		)

	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, err
	}

	lines := strings.Split(strings.TrimSpace(string(output)), "\n")

	return lines, nil

}
