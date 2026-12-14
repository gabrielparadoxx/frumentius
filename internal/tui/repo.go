package tui

import (
	"hash/fnv"
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
)

// repoLabel turns a dnf repo id into the short tag shown next to a package.
//
//	copr:copr.fedorainfracloud.org:user:project  -> copr:user/project
//	copr:copr.fedorainfracloud.org:group_x:proj  -> copr:@x/proj
//	anything else                                -> unchanged
func repoLabel(id string) string {
	if rest, ok := strings.CutPrefix(id, "copr:"); ok {
		parts := strings.Split(rest, ":")
		if len(parts) >= 3 {
			owner := parts[len(parts)-2]
			if g, ok := strings.CutPrefix(owner, "group_"); ok {
				owner = "@" + g
			}
			return "copr:" + owner + "/" + parts[len(parts)-1]
		}
	}
	return id
}

// Fixed colours for well known repos; everything else gets a stable colour
// picked from fallbackColors by hashing the repo id.
func repoColor(id string) color.Color {
	switch {
	case id == "fedora":
		return lipgloss.Color("#3C6EB4") // fedora blue
	case id == "updates":
		return lipgloss.Color("#51A2DA")
	case strings.HasPrefix(id, "updates-testing"):
		return lipgloss.Color("#E5A50A")
	case strings.HasPrefix(id, "copr:"):
		return lipgloss.Color("#9141AC")
	case strings.HasPrefix(id, "rpmfusion"):
		return lipgloss.Color("#E66100")
	case id == "pkg.go.dev":
		return lipgloss.Color("#00ADD8") // go cyan
	case id == "pypi":
		return lipgloss.Color("#3775A9") // pypi blue
	case id == "npmjs":
		return lipgloss.Color("#CB3837") // npm red
	case id == "@System" || id == "@commandline":
		return lipgloss.Color("#5E5C64")
	}
	h := fnv.New32a()
	h.Write([]byte(id))
	return fallbackColors[h.Sum32()%uint32(len(fallbackColors))]
}

var fallbackColors = []color.Color{
	lipgloss.Color("#26A269"),
	lipgloss.Color("#C64600"),
	lipgloss.Color("#1C71D8"),
	lipgloss.Color("#A51D2D"),
	lipgloss.Color("#865E3C"),
	lipgloss.Color("#2190A4"),
}

func repoBadge(id string) string {
	return lipgloss.NewStyle().
		Foreground(lipgloss.Color("#FFFFFF")).
		Background(repoColor(id)).
		Padding(0, 1).
		Render(repoLabel(id))
}
