#!/bin/sh
set -eu

export LC_ALL=C
unset TAR_OPTIONS
umask 077

usage() {
    cat <<'EOF'
Usage: install.sh --version vMAJOR.MINOR.PATCH [--bin-dir PATH] [--force]

Install a TapSift release on macOS or Linux (amd64 or arm64).
The default bin directory is $HOME/.local/bin.
Use --force to replace an existing regular file.
EOF
}

fail() {
    printf 'tapsift installer: %s\n' "$1" >&2
    exit 1
}

version=
bin_dir=
force=false
while [ "$#" -gt 0 ]; do
    case "$1" in
        --version)
            [ "$#" -ge 2 ] && [ -z "$version" ] && [ -n "$2" ] || fail 'Supply one --version.'
            version=$2
            shift 2
            ;;
        --bin-dir)
            [ "$#" -ge 2 ] && [ -z "$bin_dir" ] && [ -n "$2" ] || fail 'Supply one --bin-dir.'
            case "$2" in -*) fail 'Supply a path for --bin-dir.' ;; esac
            bin_dir=$2
            shift 2
            ;;
        --force) force=true; shift ;;
        -h|--help) usage; exit 0 ;;
        *) fail "Unknown option: $1. See --help." ;;
    esac
done

printf '%s\n' "$version" | awk '
    NR != 1 || $0 !~ /^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$/ { exit 1 }
' || fail 'Supply --version vMAJOR.MINOR.PATCH for a stable release.'

host_os=$(uname -s) || fail 'Could not detect the operating system.'
host_arch=$(uname -m) || fail 'Could not detect the processor architecture.'
case "$host_os" in
    Darwin) os=darwin ;;
    Linux) os=linux ;;
    *) fail "Unsupported operating system: $host_os." ;;
esac
case "$host_arch" in
    x86_64|amd64) arch=amd64 ;;
    arm64|aarch64) arch=arm64 ;;
    *) fail "Unsupported processor architecture: $host_arch." ;;
esac

if [ -z "$bin_dir" ]; then
    [ -n "${HOME:-}" ] || fail 'Set HOME or supply --bin-dir.'
    bin_dir=$HOME/.local/bin
fi
case "$bin_dir" in
    /*) ;;
    *) bin_dir=$(pwd -P)/$bin_dir ;;
esac
destination=$bin_dir/tapsift

check_destination() {
    if [ -L "$destination" ] || { [ -e "$destination" ] && [ ! -f "$destination" ]; }; then
        fail "Expected a regular file at $destination."
    fi
    if [ -e "$destination" ] && [ "$force" = false ]; then
        fail "$destination already exists. Use --force to replace it."
    fi
}
check_destination

command -v curl >/dev/null 2>&1 || fail 'curl is required.'
command -v tar >/dev/null 2>&1 || fail 'tar is required.'
if command -v sha256sum >/dev/null 2>&1; then
    checksum_command=sha256sum
elif command -v shasum >/dev/null 2>&1; then
    checksum_command=shasum
else
    fail 'sha256sum or shasum is required.'
fi

scratch=
stage=
cleanup() {
    [ -z "$stage" ] || rm -rf "$stage"
    [ -z "$scratch" ] || rm -rf "$scratch"
}
trap cleanup 0
trap 'exit 1' HUP INT TERM

temp_dir=${TMPDIR:-/tmp}
case "$temp_dir" in
    /*) ;;
    *) temp_dir=$(pwd -P)/$temp_dir ;;
esac
scratch=$(mktemp -d "${temp_dir%/}/tapsift-install.XXXXXXXX") || fail 'Could not create a private temporary directory.'
release_url=https://github.com/adventures92/tapsift/releases/download/$version
archive_name=tapsift_${version#v}_${os}_${arch}.tar.gz
manifest_name=tapsift_${version#v}_checksums.txt
archive=$scratch/$archive_name

download() {
    name=$1
    limit_blocks=$2
    max_bytes=$((limit_blocks * 512))
    # Bound file writes on curl versions that only check the advertised size.
    (
        ulimit -f "$limit_blocks" || exit 1
        curl -q --fail --silent --show-error --location --max-redirs 5 \
            --proto '=https' --proto-redir '=https' --connect-timeout 15 --max-time 120 \
            --max-filesize "$max_bytes" --output "$scratch/$name" "$release_url/$name"
    ) || fail "Could not download $name."
    [ "$(wc -c < "$scratch/$name")" -le "$max_bytes" ] || fail "$name exceeds the download size limit."
}

download "$manifest_name" 2048
expected=$(awk -v archive="$archive_name" '
    $2 == archive || $2 == "*" archive {
        count++
        if (NF == 2 && length($1) == 64 && $1 ~ /^[0-9a-fA-F]+$/) digest = tolower($1)
    }
    END {
        if (count != 1 || digest == "") exit 1
        print digest
    }
' "$scratch/$manifest_name") || fail "Expected exactly one valid checksum for $archive_name."

download "$archive_name" 131072
if [ "$checksum_command" = sha256sum ]; then
    sum=$(sha256sum < "$archive") || fail "Could not hash $archive_name."
else
    sum=$(shasum -a 256 < "$archive") || fail "Could not hash $archive_name."
fi
[ "${sum%% *}" = "$expected" ] || fail "Checksum mismatch for $archive_name."

# Validate the paths and types before streaming the literal binary to a private file.
(
    ulimit -f 2048 || exit 1
    tar -tzf "$archive" > "$scratch/paths" && tar -tvzf "$archive" > "$scratch/types"
) || fail "Could not inspect $archive_name."
awk '
    $0 !~ /^[-a-zA-Z0-9_.]+(\/[-a-zA-Z0-9_.]+)*$/ ||
        $0 ~ /(^|\/)\.\.?($|\/)/ || $0 ~ /^tapsift\// || seen[$0]++ { exit 1 }
    END { if (seen["tapsift"] != 1) exit 1 }
' "$scratch/paths" || fail 'The archive contains unsafe paths, duplicate entries, or no tapsift file.'

awk '
    substr($1, 1, 1) != "-" { exit 1 }
    $NF == "tapsift" && substr($1, 2, 9) ~ /[xst]/ { executable++ }
    END { if (executable != 1) exit 1 }
' "$scratch/types" || fail 'The archive must contain regular files and one executable tapsift.'

(
    ulimit -f 131072 || exit 1
    tar -xOzf "$archive" -- tapsift > "$scratch/tapsift"
) || fail "Could not extract tapsift from $archive_name."
[ -s "$scratch/tapsift" ] || fail 'The tapsift executable is empty.'

mkdir -p "$bin_dir" || fail "Could not create $bin_dir."
bin_dir=$(CDPATH='' cd -P "$bin_dir" && pwd -P) || fail "Could not resolve $bin_dir."
destination=$bin_dir/tapsift
stage=$(mktemp -d "${bin_dir%/}/.tapsift-install.XXXXXXXX") || fail "Could not stage the install in $bin_dir."
cp "$scratch/tapsift" "$stage/tapsift" || fail 'Could not stage the executable.'
chmod 755 "$stage/tapsift" || fail 'Could not set executable permissions.'
check_destination
if [ "$force" = true ] && [ -f "$destination" ]; then
    mv -f "$stage/tapsift" "$bin_dir/" || fail "Could not replace $destination."
else
    # Linking into the directory uses the literal source basename and never clobbers it.
    ln "$stage/tapsift" "$bin_dir/" || fail "Could not install $destination."
fi

printf 'Installed TapSift %s at %s\n' "$version" "$destination"
case ":${PATH:-}:" in
    *":$bin_dir:"*) ;;
    *) printf 'Add %s to PATH to run tapsift from any directory.\n' "$bin_dir" ;;
esac
