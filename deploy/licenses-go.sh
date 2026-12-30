#!/bin/sh
# Writes the licenses of everything a Go program is built from — the Go
# standard library and each module that puts a package into it — to standard
# output. Run it with the program's own build environment (GOOS, CGO_ENABLED):
# that decides which modules are in.
#
#   sh deploy/licenses-go.sh <package>
#
# A module without a license file stops it: such a program is not to be shipped
# before somebody has looked.
set -eu

package=${1:?usage: licenses-go.sh <package>}

# The license and notice files of one folder; .go files named so are code.
files() {
	find "$1" -maxdepth 1 -type f \
		\( -iname 'license*' -o -iname 'licence*' -o -iname 'copying*' -o -iname 'notice*' -o -iname 'patents*' \) \
		! -name '*.go' | sort
}

section() { # heading, files
	printf '\n%s\n%s\n' "================================================================================" "$1"
	printf '%s\n' "$2" | while IFS= read -r file; do
		printf '\n---- %s\n\n' "$(basename "$file")"
		tr -d '\r' <"$file"
		echo
	done
}

echo "This program contains the software below, each under its own license."

section "Go standard library $(go env GOVERSION)" "$(files "$(go env GOROOT)")"

# Module, version, its folder and the folder of a package it gives: a package
# taken over from elsewhere keeps its own license in its own folder.
list=$(go list -deps -f '{{if .Module}}{{if not .Module.Main}}{{.Module.Path}}|{{.Module.Version}}|{{.Module.Dir}}|{{.Dir}}{{end}}{{end}}' "$package" | sort -u)
[ -n "$list" ] || { echo "licenses-go.sh: $package has no modules" >&2; exit 1; }

printf '%s\n' "$list" | cut -d'|' -f1-3 | sort -u | while IFS='|' read -r module version root; do
	[ -n "$(files "$root" | grep -i 'licen[sc]e\|copying')" ] ||
		{ echo "licenses-go.sh: $module $version has no license file" >&2; exit 1; }
	found=$(
		files "$root"
		printf '%s\n' "$list" | awk -F'|' -v m="$module" '$1 == m { print $4 }' | while IFS= read -r dir; do
			while [ "$dir" != "$root" ] && [ "${#dir}" -gt "${#root}" ]; do
				files "$dir"
				dir=$(dirname "$dir")
			done
		done | sort -u
	)
	section "$module $version" "$found"
done
