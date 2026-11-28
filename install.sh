#!/bin/sh
set -eu
main() (
    [ "$(uname -s)" = Linux ] || { echo "Linux required" >&2; exit 1; }
    case "$(uname -m)" in
        x86_64) arch=amd64 ;;
        aarch64|arm64) arch=arm64 ;;
        armv7l) arch=arm ;;
        *) echo "Unsupported CPU: $(uname -m)" >&2; exit 1 ;;
    esac
    clients=bdpan-headless
    if [ "$#" -eq 1 ] && [ "$1" = --desktop ] && [ "$arch" = amd64 ]; then
        clients="bdpan-headless bdpan-manager"
    elif [ "$#" -ne 0 ]; then
        echo 'Usage: install.sh [--desktop (x86-64 only)]' >&2; exit 1
    fi
    base=https://github.com/skygunner/bdpan-manager/releases/download/v1.1.0
    dest="$HOME/.local/bin"
    mkdir -p "$dest"
    tmp=$(mktemp -d "$dest/.bdpan-install.XXXXXXXX")
    trap 'rm -f "$tmp"/*; rmdir "$tmp"' EXIT
    cd "$tmp"
    curl -fsSLO "$base/SHA256SUMS"
    for client in $clients; do
        file="$client-linux-$arch"
        curl -fsSLO "$base/$file"
        awk -v name="$file" '$2 == name { print; found++ } END { if (found != 1) exit 1 }' SHA256SUMS > selected
        sha256sum -c selected
        chmod 755 "$file"
    done
    for client in $clients; do
        mv -f "$client-linux-$arch" "$dest/$client"
        echo "Installed $dest/$client"
    done
)
main "$@"
