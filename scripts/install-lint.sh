#!/bin/sh
# Install the pinned official build locally, without modifying PATH or go.mod.
set -eu
version=$1
dest=$2
host="$(go env GOHOSTOS)-$(go env GOHOSTARCH)"
case "$host" in
  darwin-amd64) sha=7710ab59de86192b35ec8426689c2f872a76ee4bd9bb32d1b5250a46bcdbe073 ;;
  darwin-arm64) sha=8f3104e0d219eab74e020263cc3b7a19f5b8868bbf4778ccce2eaaa86bfe5bcf ;;
  linux-amd64)  sha=9bb2f6f4a1d527a30f4dbf185efcb6435e86578f3bef62eb0a476467ca15e758 ;;
  linux-arm64)  sha=528fd13315d32c624407cbd1f8e0193cbb469c3911ff5c998fbc5a40091e1066 ;;
  *) echo "No pinned golangci-lint build for $host. Set LINT to a local executable." >&2; exit 1 ;;
esac

mkdir -p "$(dirname "$dest")"
tmp=$(mktemp -d "$(dirname "$dest")/lint.XXXXXXXX")
trap 'rm -rf "$tmp"' EXIT
name="golangci-lint-$version-$host"
url="https://github.com/golangci/golangci-lint/releases/download/v$version/$name.tar.gz"
curl --proto '=https' --proto-redir '=https' --fail --silent --show-error --location \
  --retry 2 "$url" -o "$tmp/package.tar.gz"
(
  cd "$tmp"
  if command -v sha256sum >/dev/null 2>&1; then
    echo "$sha  package.tar.gz" | sha256sum -c -
  else
    echo "$sha  package.tar.gz" | shasum -a 256 -c -
  fi
  tar -xzf package.tar.gz "$name/golangci-lint"
  test "$("./$name/golangci-lint" version --short)" = "$version"
  # The tar entry predates this installer. Give make the installation timestamp.
  touch "$name/golangci-lint"
)
mv "$tmp/$name/golangci-lint" "$dest"
