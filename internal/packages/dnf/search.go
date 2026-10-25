package dnf

import (
	"strings"
	"os/exec"
	"slices"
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
	/*
	related := exec.Command(
		"dnf",
		"-q",
		"repoquery",
		query+"*",
		"--queryformat",
		"%{name}\n",
		"--exclude",
		query+"*",
		"|",
		"sort",
		"-u",
		)

	routput, err := related.CombinedOutput()
	if err != nil {
		return nil, err
	}*/ 

	lines := strings.Split(
		strings.TrimSpace(string(output)), "\n",
		)

	/*rlines := strings.Split(
		strings.TrimSpace(string(routput)), "\n",
		)*/


	//slices.Reverse(rlines)
	slices.Reverse(lines)

	//search := append(lines, rlines...)


	return lines, nil

}
