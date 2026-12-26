# Built on COPR. Source1 holds the Go modules frumentius is built from, since
# builds have no network. To make it, in a checkout of the tag:
#
#   go mod vendor && tar -cJf frumentius-VERSION-vendor.tar.xz vendor

%global gomodulesmode GO111MODULE=on

Name:           frumentius
Version:        0.1.0
Release:        1%{?dist}
Summary:        One terminal screen for all the package managers on Fedora

# frumentius and most of its modules are MIT, golang.org/x/* and
# github.com/atotto/clipboard are BSD-3-Clause
License:        MIT AND BSD-3-Clause
URL:            https://github.com/gabrielparadoxx/frumentius
Source0:        %{url}/archive/refs/tags/v%{version}/%{name}-%{version}.tar.gz
Source1:        %{url}/releases/download/v%{version}/%{name}-%{version}-vendor.tar.xz

ExclusiveArch:  %{golang_arches_future}

BuildRequires:  go-rpm-macros
BuildRequires:  golang >= 1.26.7

Requires:       dnf5
Requires:       sudo
# the other package managers: only those installed are used
Suggests:       flatpak
Suggests:       cargo
Suggests:       nodejs-npm
Suggests:       uv
Suggests:       pipx
Suggests:       golang

%description
Search dnf, flatpak, cargo, npm, uv, pipx and go together, see what is
installed with its updates and known vulnerabilities, and review every change
before it happens. Known supply chain attacks are refused.

%prep
%autosetup -p1 -a1
# the licences of the modules compiled in, which ask to come along
find vendor -iname 'LICENSE*' | sort | while read -r f; do
    printf '== %s\n\n' "$(dirname "${f#vendor/}")"; cat "$f"; echo
done > THIRD-PARTY-LICENSES

%build
export GOTOOLCHAIN=local
export GO_LDFLAGS="-X main.version=v%{version}"
%gobuild -o %{name} ./cmd

%install
install -Dpm 0755 %{name} %{buildroot}%{_bindir}/%{name}

%check
export GOTOOLCHAIN=local
go test -mod=vendor ./...
test "$(./%{name} --version)" = "%{name} v%{version}"

%files
%license LICENSE THIRD-PARTY-LICENSES
%doc README.md CHANGELOG.md
%{_bindir}/%{name}

%changelog
* Sat Dec 26 2026 gabrielparadoxx <gabrielparadoxx@users.noreply.github.com> - 0.1.0-1
- First release
