package flatpak

import "sync"

// ListInstalled lists every installed app, runtime and extension, with
// Status Upgradable for those with an update waiting.
func ListInstalled() ([]App, error) {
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
		out, err = run("list", "--columns=application,name,version,branch,installation,origin,description")
	}()
	_, ups, _ := state() // usually cached, else loads alongside
	wg.Wait()
	if err != nil {
		return nil, err
	}
	var apps []App
	branches := map[string]int{}
	for _, f := range rows(out) {
		if len(f) < 6 {
			continue
		}
		a := App{ID: f[0], Name: f[1], Version: f[2], Branch: f[3], Installation: f[4], Remote: f[5],
			Status: Installed}
		if len(f) >= 7 {
			a.Summary = f[6]
		}
		if ups[a.Ref()] {
			a.Status = Upgradable
		}
		branches[a.ID]++
		apps = append(apps, a)
	}
	for i := range apps {
		apps[i].MultiBranch = branches[apps[i].ID] > 1
	}
	return apps, nil
}
