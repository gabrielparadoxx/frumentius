# frumentius

One terminal screen for all the package managers on your Fedora system. Search
them together, see what is installed, and review every change before it happens.

![frumentius searching, reviewing, installing and updating packages](docs/demo.gif)

It is named after Saint Frumentius, the first bishop of Aksum.

## Package managers

| Source  | What it finds                                              |
|---------|------------------------------------------------------------|
| dnf     | Fedora's packages and your other repositories (COPR, RPM Fusion…) |
| flatpak | desktop apps from your remotes, such as Flathub            |
| cargo   | Rust programs from crates.io                               |
| npm     | Node.js command line tools from npmjs.com                  |
| uv      | Python tools from PyPI                                     |
| pipx    | the same Python tools, installed with pipx                 |
| go      | Go programs from pkg.go.dev                                |

You only need the ones you use. `alt+f` shows which are installed, and turns
each one on or off for searches.

For cargo, npm, uv, pipx and go, only packages that install a program are
listed, not libraries. Some little used npm, PyPI and Go packages are left out
too, because copycats are common among them. Typing the exact name still finds
the PyPI and Go ones.

## Install

You need Fedora with **dnf5**. dnf 4 is not supported: the dnf source is then
turned off, and the others still work.

### With dnf (recommended)

From [COPR](https://copr.fedorainfracloud.org/coprs/gabrielparadoxx/frumentius/),
for Fedora 44, 45 and Rawhide on 64-bit Intel and AMD computers. New versions
come with your normal system updates.

```sh
sudo dnf copr enable gabrielparadoxx/frumentius
sudo dnf install frumentius
```

### Download

The [latest release](https://github.com/gabrielparadoxx/frumentius/releases/latest)
has the program as a `.tar.gz`, for 64-bit Intel and AMD computers, and
`SHA256SUMS` to check it with:

```sh
curl -LO https://github.com/gabrielparadoxx/frumentius/releases/download/v0.1.0/frumentius-v0.1.0-linux-amd64.tar.gz
curl -LO https://github.com/gabrielparadoxx/frumentius/releases/download/v0.1.0/SHA256SUMS
sha256sum -c --ignore-missing SHA256SUMS
```

It should say `frumentius-v0.1.0-linux-amd64.tar.gz: OK`. If it says `FAILED`,
the download is damaged or was changed: delete it and download it again. If it
is fine, install it:

```sh
tar xzf frumentius-v0.1.0-linux-amd64.tar.gz
install -Dm755 frumentius-v0.1.0-linux-amd64/frumentius ~/.local/bin/frumentius
```

### Build it yourself

This needs Go 1.26.7 or newer.

```sh
git clone https://github.com/gabrielparadoxx/frumentius.git
cd frumentius
go build -o frumentius ./cmd
install -Dm755 frumentius ~/.local/bin/frumentius
```

### Start it

```sh
frumentius
```

`frumentius --version` says which version you have.

Start it as your normal user, not with `sudo`. It asks for your password when a
change needs it.

## Use

1. Type a name to search every source at once.
2. Press `tab` to mark what you want. Marks stay when you search for something else.
3. Press `enter` to see what would change.
4. Press `y` to apply it, or `esc` to go back.

| Key       | What it does                                         |
|-----------|------------------------------------------------------|
| `tab`     | mark to install or update                            |
| `alt+x`   | mark an installed package to remove                  |
| `enter`   | review the marked packages                           |
| `alt+i`   | installed packages, updates and vulnerabilities      |
| `f5`      | update the whole system with dnf, reviewed first     |
| `alt+s`   | search descriptions too                              |
| `alt+f`   | choose the sources                                   |
| `f1`      | every key                                            |
| `esc`     | back, or quit from the search screen                 |

The mouse works too: click, right click to mark, scroll, and drag to copy text.

Go programs can also be found by their full path, as in
`github.com/jesseduffield/lazygit`.

## Safety

- **Nothing changes without a review.** It lists the packages, dependencies,
  sizes and flatpak permissions that the package managers report, and only `y`
  goes on.
- **Known malware is refused.** cargo, npm, uv, pipx and go packages are checked
  against [OSV.dev](https://osv.dev) before they are installed, along with the
  dependencies that can be worked out. If the check fails, for example offline,
  the review says so and the choice is yours.
- **You get the version you reviewed** from cargo, npm, uv, pipx and go.
- **`sudo` is locked again** before cargo, npm, uv, pipx or go run, so code from
  a package can't use the password you just typed.
- **Installed packages are checked** for known vulnerabilities (`alt+i`, then
  `alt+v`). dnf packages use Fedora's security advisories. Flatpak apps are not
  checked, because flatpak publishes no such data.

A clean check only means that nothing is *known* to be wrong. A long list of
vulnerabilities is not always a danger either: many are in parts of a library
that the program never uses.

## Good to know

- **Python tools** installed with uv use the system's Python, not one that uv
  downloads. A tool that doesn't support that version is refused, with the reason.
- **Broken Python tools**, whose Python is gone after a system upgrade, are
  marked `✗ broken`. Update them to repair them.
- **cargo and go build from source**, which can take several minutes.
- **`f5` only updates dnf packages.** For the rest, press `alt+i`, then `alt+a`
  to mark every update.
- **Go paths are taken literally.** A project that moved to a new path may only
  have old versions at the old one.
- **Flatpak needs its list of apps** before a search finds any. A desktop
  downloads it by itself; on a server, run `sudo flatpak update --appstream`.
- **Removing a flatpak app leaves its runtime behind.** To clean up, run
  `flatpak uninstall --unused`.

## Known issues

- Go programs built with Fedora's Go can show vulnerabilities that their Go
  version already fixes.
- Marking a uv tool that is already up to date offers to install it again.
- The info pane can briefly show the previous package's details.

## Files and network

- `~/.config/frumentius/sources.json`: the sources you turned off
- `~/.cache/frumentius/`: package details from the registries, safe to delete

Searches go to the registries of the sources you leave on. The names and
versions of the packages being checked go to OSV.dev, also once at startup for
installed cargo, npm, uv, pipx and go programs. Like any website, those sites
see your IP address. frumentius itself collects nothing about you and sends
nothing to its author.

## Development

```sh
go vet ./...
go test ./...
```

| Folder              | What is in it                                   |
|---------------------|-------------------------------------------------|
| `cmd`               | the entry point                                 |
| `internal/tui`      | the screens                                     |
| `internal/packages` | one package per package manager                 |
| `internal/security` | the OSV.dev and Fedora advisory checks          |
| `internal/run`      | runs the commands and shows their output        |
| `packaging`         | the RPM spec for COPR                           |

## License

[MIT](LICENSE)
