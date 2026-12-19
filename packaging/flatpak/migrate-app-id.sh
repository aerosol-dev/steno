#!/usr/bin/env bash
# Copy config, meeting data and model files from the old org.autoschool.Steno
# Flatpak data dir into dev.aerosol.Steno before first launch of the new app.
set -euo pipefail

old_id="org.autoschool.Steno"
new_id="dev.aerosol.Steno"
home="${HOME:?HOME is required}"
old_root="$home/.var/app/$old_id"
new_root="$home/.var/app/$new_id"
old_auto="$home/.config/autostart/$old_id.desktop"
new_auto="$home/.config/autostart/$new_id.desktop"

if command -v flatpak >/dev/null 2>&1 && flatpak ps --columns=application 2>/dev/null | grep -Fxq "$old_id"; then
  echo "$old_id is still running. Close it before migrating, then run this script again." >&2
  exit 1
fi

rewrite_id() {
  local file="$1"
  local tmp="${file}.migrate.$$"
  sed "s/org\.autoschool\.Steno/dev.aerosol.Steno/g" "$file" > "$tmp"
  chmod --reference="$file" "$tmp" 2>/dev/null || chmod 644 "$tmp"
  mv "$tmp" "$file"
}

changed=0

if [ -d "$old_root/config" ] && [ -n "$(ls -A "$old_root/config" 2>/dev/null)" ]; then
  if [ -e "$new_root/config/steno/config.json" ]; then
    echo "config already exists at $new_root/config/steno/config.json, keeping it"
  else
    mkdir -p "$new_root/config"
    cp -a "$old_root/config/." "$new_root/config/"
    if [ -f "$new_root/config/steno/config.json" ]; then
      rewrite_id "$new_root/config/steno/config.json"
    fi
    echo "copied config to $new_root/config"
    changed=1
  fi
fi

if [ -d "$old_root/data" ] && [ -n "$(ls -A "$old_root/data" 2>/dev/null)" ]; then
  if [ -e "$new_root/data/steno/steno.db" ]; then
    echo "data already exists at $new_root/data/steno/steno.db, keeping it"
  else
    mkdir -p "$new_root/data"
    cp -a "$old_root/data/." "$new_root/data/"
    echo "copied data to $new_root/data"
    changed=1
  fi
fi

if [ -f "$old_auto" ]; then
  if [ -e "$new_auto" ]; then
    echo "new autostart already exists at $new_auto, removing old entry"
    rm -f "$old_auto"
  else
    mkdir -p "$(dirname "$new_auto")"
    tmp="${new_auto}.tmp.$$"
    sed "s/org\.autoschool\.Steno/dev.aerosol.Steno/g" "$old_auto" > "$tmp"
    chmod --reference="$old_auto" "$tmp" 2>/dev/null || chmod 644 "$tmp"
    mv "$tmp" "$new_auto"
    rm -f "$old_auto"
    echo "moved autostart entry to $new_auto"
  fi
  changed=1
fi

if [ "$changed" -eq 0 ]; then
  echo "nothing to migrate for $old_id"
  exit 0
fi

if [ -d "$home/.config/hypr" ] && grep -RqsF "$old_id" "$home/.config/hypr" 2>/dev/null; then
  echo "note: found $old_id in ~/.config/hypr. Update manual autostart lines to $new_id."
fi

echo "migration complete. Old data is still at $old_root until you uninstall $old_id."
echo "run: flatpak run $new_id"
