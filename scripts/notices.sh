#!/bin/sh
# Collect notices for dependencies of the shipped binaries, excluding dev tools.
set -eu
cd "$(dirname "$0")/.."
mkdir -p resources
{
  for target in darwin/arm64 darwin/amd64 windows/amd64; do
    GOOS=${target%/*} GOARCH=${target#*/} CGO_ENABLED=0 go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/kestray
  done
} | LC_ALL=C sort -u | while read -r module version dir; do
  printf '\n%s %s\n\n' "$module" "$version"
  found=0
  for file in LICENSE LICENSE.md LICENSE.txt UNLICENSE NOTICE NOTICE.md SQLITE-LICENSE; do
    if [ -f "$dir/$file" ]; then
      cat "$dir/$file"
      printf '\n'
      found=1
    fi
  done
  if [ "$module" = github.com/egoist/mygo ]; then
    cat "$dir/plugins/permissionflow/NOTICE.md"
    printf '\n'
  fi
  if [ "$found" = 0 ]; then echo "Missing notice for $module" >&2; exit 1; fi
done > resources/ThirdPartyNotices.txt

# The menu bar uses original Kestray artwork. Only Lucide is embedded.
{
  printf '\nLucide icons (https://www.shadcn.io/icons/lucide)\n\n'
  cat scripts/licenses/lucide.txt
} >> resources/ThirdPartyNotices.txt
