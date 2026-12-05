package cargo

import (
	"fmt"
	"strconv"
	"strings"
)

// Info describes c, laid out like `dnf info`. Everything comes from the
// search already, so there is nothing to wait for.
func Info(c Crate) string {
	var b strings.Builder
	if c.Description != "" {
		b.WriteString(c.Description + "\n\n")
	}
	field := func(k, v string) {
		if v != "" {
			fmt.Fprintf(&b, "%-15s: %s\n", k, v) // same column as dnf info
		}
	}
	field("Name", c.Name)
	field("Version", c.Version)
	if c.InstalledVersion != "" && c.InstalledVersion != c.Version {
		field("Installed", c.InstalledVersion)
	}
	field("Programs", strings.Join(c.Bins, ", "))
	field("License", c.License)
	field("Rust version", c.RustVersion)
	if c.Downloads > 0 {
		field("Downloads", groupDigits(c.Downloads))
	}
	if c.Size > 0 {
		field("Source size", FormatSize(c.Size))
	}
	field("Repository", c.Repository)
	if c.Homepage != c.Repository {
		field("Homepage", c.Homepage)
	}
	field("crates.io", "https://crates.io/crates/"+c.Name)
	return strings.TrimRight(b.String(), "\n")
}

// groupDigits prints 1234567 as 1,234,567.
func groupDigits(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
