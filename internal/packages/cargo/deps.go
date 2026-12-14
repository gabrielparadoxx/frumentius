package cargo

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
)

// Module is a crate at one version: something a crate is built with.
type Module struct{ Name, Version string }

var (
	lockMu    sync.Mutex
	lockCache = map[string][]Module{} // "crate@version" -> its Cargo.lock, for this run
)

// LockedDeps lists the crates in the Cargo.lock published with a crate,
// which `cargo install --locked` builds with. It holds more than what is
// built here: tests' crates and other systems' too. A crate published
// without one gives an error.
func LockedDeps(name, version string) ([]Module, error) {
	key := name + "@" + version
	lockMu.Lock()
	mods, ok := lockCache[key]
	lockMu.Unlock()
	if ok {
		return mods, nil
	}
	n := url.PathEscape(name)
	req, err := http.NewRequest("GET", fmt.Sprintf("https://static.crates.io/crates/%s/%s-%s.crate", n, n, url.PathEscape(version)), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("crates.io: %s", resp.Status)
	}
	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(io.LimitReader(gz, 512<<20))
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("%s has no Cargo.lock", key)
		}
		if err != nil {
			return nil, err
		}
		if path.Clean(h.Name) != name+"-"+version+"/Cargo.lock" {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(tr, 16<<20))
		if err != nil {
			return nil, err
		}
		mods = parseLock(string(b))
		lockMu.Lock()
		lockCache[key] = mods
		lockMu.Unlock()
		return mods, nil
	}
}

// parseLock reads the [[package]] blocks that come from a registry; the
// crate itself has no source.
func parseLock(s string) []Module {
	var out []Module
	for _, block := range strings.Split(s, "[[package]]")[1:] {
		f := map[string]string{}
		for _, l := range strings.Split(block, "\n") {
			if k, v, ok := strings.Cut(l, " = "); ok {
				f[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
			}
		}
		if strings.HasPrefix(f["source"], "registry+") && f["name"] != "" && f["version"] != "" {
			out = append(out, Module{f["name"], f["version"]})
		}
	}
	return out
}
