# Changelog

## v0.1.0

The first release.

- Search dnf, flatpak, cargo, npm, uv, pipx and go together, by name or by
  description
- Mark packages from any of them, review what would change, and apply it all in
  one go
- See what is installed, with the updates waiting and the known vulnerabilities
- Update the whole system with `f5`, reviewed first
- Refuse known supply chain attacks, using OSV.dev
- Choose the sources, use the mouse, copy text from any pane

Fixed since the last development version:

- `f5` right after the start said there was no dnf
- The review missed that npm would stop at a command another package manager
  had already put in the same folder
- Over SSH, installing, updating or removing a system flatpak app failed after
  the download; it now runs with sudo where a password is needed
- Flatpak updates were not shown when one remote could not be read, as happens
  over SSH
- Flatpak searches found nothing, without a reason, on a system that never
  downloaded the list of apps; now it says how to get it
- A search with nothing found yet says it is still searching
- `--version` and `--help`
