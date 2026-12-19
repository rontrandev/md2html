#!/bin/sh
set -eu

repo=https://github.com/rontrandev/md2html
case "$(uname -s)" in Darwin) os=darwin ;; Linux) os=linux ;; *) echo "Only macOS and Linux are supported." >&2; exit 1 ;; esac
case "$(uname -m)" in x86_64|amd64) arch=amd64 ;; arm64|aarch64) arch=arm64 ;; *) echo "Unsupported CPU architecture." >&2; exit 1 ;; esac
for tool in curl mktemp; do command -v "$tool" >/dev/null 2>&1 || { echo "$tool is required." >&2; exit 1; }; done
if command -v sha256sum >/dev/null 2>&1; then checksum=sha256sum
elif command -v shasum >/dev/null 2>&1; then checksum=shasum
else echo "sha256sum or shasum is required." >&2; exit 1; fi
latest=$(curl -fsSL -o /dev/null -w '%{url_effective}' "$repo/releases/latest")
version=${latest##*/}
case "$version" in v[0-9]*.[0-9]*.[0-9]*) ;; *) echo "Could not find a published release." >&2; exit 1 ;; esac
case "$version" in *[!a-zA-Z0-9._-]*) echo "Invalid release version." >&2; exit 1 ;; esac
asset=md2html_${os}_${arch}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
curl -fsSL "$repo/releases/download/$version/$asset" -o "$tmp/$asset"
curl -fsSL "$repo/releases/download/$version/SHA256SUMS" -o "$tmp/SHA256SUMS"
expected=$(awk -v name="$asset" '$2 == name { print $1 }' "$tmp/SHA256SUMS")
if [ "$checksum" = sha256sum ]; then actual=$(sha256sum "$tmp/$asset"); else actual=$(shasum -a 256 "$tmp/$asset"); fi
actual=${actual%% *}
[ -n "$expected" ] && [ "$expected" = "$actual" ] || { echo "Checksum verification failed." >&2; exit 1; }
install_dir=${MD2HTML_INSTALL_DIR:-"$HOME/.local/bin"}
mkdir -p "$install_dir"
# Rename within the destination directory so an existing executable remains intact on failure.
staged=$(mktemp "$install_dir/.md2html.XXXXXXXX")
trap 'rm -rf "$tmp"; rm -f "$staged"' EXIT HUP INT TERM
cat "$tmp/$asset" > "$staged"
chmod 755 "$staged"
mv -f "$staged" "$install_dir/md2html"
echo "Installed md2html $version to $install_dir/md2html"
if [ "$os" = "darwin" ]; then
  "$install_dir/md2html" __install-app --if-exists || true
fi
case ":$PATH:" in *":$install_dir:"*) ;; *) echo "Add $install_dir to your PATH to run md2html." ;; esac
