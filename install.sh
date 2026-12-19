#!/bin/sh
set -eu

base_url=${SCHADES_RELEASE_URL:-https://github.com/6namdang/schades-releases/releases/latest/download}

case "$(uname -s)" in
  Linux) platform=linux ;;
  Darwin) platform=darwin ;;
  *)
    printf 'Unsupported operating system: %s\n' "$(uname -s)" >&2
    exit 1
    ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *)
    printf 'Unsupported architecture: %s\n' "$(uname -m)" >&2
    exit 1
    ;;
esac

asset="schades-$platform-$arch"
install_dir="$HOME/.local/bin"
target="$install_dir/schades"
mkdir -p "$install_dir"
if [ -d "$target" ]; then
  printf 'Cannot install: %s is a directory.\n' "$target" >&2
  exit 1
fi

staged=$(mktemp "$install_dir/.schades.XXXXXXXX")
trap 'rm -f "$staged"' 0
trap 'exit 1' HUP INT TERM
curl -fsSL --output "$staged" -- "${base_url%/}/$asset"
if [ ! -s "$staged" ]; then
  printf 'The downloaded binary is empty.\n' >&2
  exit 1
fi
chmod 755 "$staged"
mv -f "$staged" "$target"
printf 'Installed %s\n' "$target"
case ":$PATH:" in
  *":$install_dir:"*) ;;
  *) printf 'To use it in this shell, run: export PATH="$HOME/.local/bin:$PATH"\n' ;;
esac
