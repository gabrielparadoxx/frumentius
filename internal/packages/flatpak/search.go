package flatpak

import (
	"strings"
	"sync"

	"frumentius/internal/packages/match"
)

// Search returns the apps whose id or name contains query. flatpak's own
// search also matches descriptions, which floods the list, so those are
// dropped, unless descriptions is set: then every app whose id, name or
// summary holds all the words of query is kept. Every branch is its own
// result (extensions and runtimes come in one branch per runtime
// version); flatpak lists the newest first.
func Search(query string, descriptions bool) ([]App, error) {
	if !Available() {
		return nil, nil
	}
	var (
		out string
		err error
		wg  sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		out, err = run("search", "--columns=application,name,version,branch,remotes,description", searchTerm(query, descriptions))
	}()
	inst, ups, remInst := state() // usually cached, else loads alongside
	wg.Wait()
	if err != nil {
		// "No matches found" exits non-zero
		return nil, nil
	}

	q := strings.ToLower(query)
	seen := map[string]bool{}
	branches := map[string]int{}
	var apps []App
	for _, f := range rows(out) {
		if len(f) < 5 {
			continue
		}
		a := App{ID: f[0], Name: f[1], Version: f[2], Branch: f[3]}
		if len(f) >= 6 {
			a.Summary = f[5]
		}
		if seen[a.Ref()] {
			continue
		}
		if descriptions {
			if !match.Words(query, a.ID, a.Name, a.Summary) {
				continue
			}
		} else if !strings.Contains(strings.ToLower(a.ID), q) && !strings.Contains(strings.ToLower(a.Name), q) {
			continue
		}
		seen[a.Ref()] = true
		branches[a.ID]++
		a.Remote, a.Installation = pickRemote(strings.Split(f[4], ","), remInst)
		if in, ok := inst[a.Ref()]; ok {
			a.Status = Installed
			a.Remote, a.Installation = in.origin, in.installation
			if ups[a.Ref()] {
				a.Status = Upgradable
			}
		}
		apps = append(apps, a)
	}
	for i := range apps {
		apps[i].MultiBranch = branches[apps[i].ID] > 1
	}
	return apps, nil
}

// searchTerm is what flatpak search is given. It looks for its text as a
// whole, so for a description search of several words ("dns server") it
// gets the longest one and the rest are checked here.
func searchTerm(query string, descriptions bool) string {
	if !descriptions {
		return query
	}
	term := query
	if words := strings.Fields(query); len(words) > 0 {
		term = words[0]
		for _, w := range words[1:] {
			if len(w) > len(term) {
				term = w
			}
		}
	}
	return term
}
