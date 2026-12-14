package pipx

import (
	"slices"
	"testing"
)

func TestParseList(t *testing.T) {
	got := parseList([]byte(`{"venvs":{
		"httpie":{"metadata":{"main_package":{"package":"httpie","package_version":"3.2.2","apps":["http","https"],"suffix":""}}},
		"pycowsay-old":{"metadata":{"main_package":{"package":"pycowsay","package_version":"0.0.0.2","apps":["pycowsay"],"suffix":"_old"}}}}}`))
	if h := got["httpie"]; h.Name != "httpie" || h.Version != "3.2.2" || h.Env != "" || !slices.Equal(h.Bins, []string{"http", "https"}) {
		t.Errorf("httpie = %+v", h)
	}
	if c := got["pycowsay-old"]; c.Name != "pycowsay" || c.Env != "pycowsay-old" || !slices.Equal(c.Bins, []string{"pycowsay_old"}) {
		t.Errorf("pycowsay-old = %+v", c)
	}
	r := Request{Remove: []Package{{Name: "pycowsay", Env: "pycowsay-old"}}}
	if cmd := r.Commands()[0]; !slices.Equal(cmd, []string{"pipx", "uninstall", "pycowsay-old"}) {
		t.Errorf("uninstall = %v", cmd)
	}
}
