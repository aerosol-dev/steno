#!/usr/bin/env bash
# Install a prebuilt steno Flatpak bundle for the current user.
set -euo pipefail
bundle="${1:-dist/steno-x86_64.flatpak}"
if ! command -v flatpak >/dev/null 2>&1; then
  echo "flatpak is required" >&2
  exit 1
fi
if [ ! -f "$bundle" ]; then
  echo "bundle not found: $bundle" >&2
  echo "build it with: make flatpak-bundle" >&2
  exit 1
fi
if ! flatpak remotes --columns=name | grep -qw flathub; then
  flatpak remote-add --if-not-exists --user flathub https://dl.flathub.org/repo/flathub.flatpakrepo
fi
flatpak install --user --bundle --noninteractive --reinstall "$bundle"
echo "installed. run: flatpak run org.autoschool.Steno"
