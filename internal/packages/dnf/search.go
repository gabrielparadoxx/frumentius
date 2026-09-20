package dnf

import (
	"fmt"
	"os/exec"
	//"frumentius/internal/packages/dnf/dnf_search"

)

func Search() {
	query := "firefox"

	cmd := exec.Command("dnf", "-q", "repoquery", query+"*", "%{name}.%{arch}\n")

	output, err := cmd.CombinedOutput()
	if err != nil {
		fmt.Println("Error:", err)
	}

	fmt.Println(string(output))

}
