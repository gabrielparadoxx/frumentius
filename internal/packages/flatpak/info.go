package flatpak

import (
	"fmt"
	"os/exec"
	"strings"
)

// Info returns flatpak's description of app: `flatpak info` when it is
// installed, `flatpak remote-info` otherwise, laid out like `dnf info`.
func Info(app App) (string, error) {
	flag := "--" + app.Installation
	var out []byte
	var err error
	if app.Status != NotInstalled {
		out, err = exec.Command("flatpak", "info", flag, app.Ref()).CombinedOutput()
	} else {
		out, err = exec.Command("flatpak", "remote-info", flag, app.Remote, app.Ref()).CombinedOutput()
	}
	return dnfStyle(strings.Trim(string(out), "\n")), err
}

// dnfStyle turns flatpak's right-aligned fields
//
//	            ID: org.gnome.Fractal
//	Installed Size: 79.7 MB
//
// into dnf's left-aligned ones, so every source's info pane looks alike:
//
//	ID             : org.gnome.Fractal
//	Installed Size : 79.7 MB
//
// The first line is the app's title ("Fractal - Chat on Matrix") and is
// left alone, whatever it holds; so is anything that isn't a field.
func dnfStyle(out string) string {
	lines := strings.Split(out, "\n")
	title := true
	for i, l := range lines {
		l = strings.ReplaceAll(l, " ", " ") // flatpak's "31.2 MB" uses a no-break space
		lines[i] = l
		if title {
			if strings.TrimSpace(l) != "" {
				title = false
			}
			continue
		}
		key, val, ok := strings.Cut(l, ":")
		key = strings.TrimSpace(key)
		if !ok || key == "" || len(key) > 15 || strings.ContainsAny(key, "/\t") {
			continue
		}
		lines[i] = strings.TrimRight(fmt.Sprintf("%-15s: %s", key, strings.TrimSpace(val)), " ")
	}
	return strings.Join(lines, "\n")
}
