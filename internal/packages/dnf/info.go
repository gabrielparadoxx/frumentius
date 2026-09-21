package dnf

import(
	"os/exec"
)

func Info(query string) (string,error){

	cmd := exec.Command(
		"dnf",
		"info",
		query,
		)

	output, err := cmd.CombinedOutput()
	if err != nil {
		return "\n\n\n"+` 	/\_/\
		   ( o.o )    ?
 	> ^ <`, err	}
	
	return string(output), nil
}
