#!/bin/sh
# Install a public Mitosis GitHub release with checksum verification.
set -eu

REPO=${MITOSIS_REPO:-butterball04/mitosis}
VERSION=${VERSION:-latest}
INSTALL_DIR=${INSTALL_DIR:-/usr/local/bin}

log() { printf '[mitosis-install] %s\n' "$*"; }
die() { printf '[mitosis-install] ERROR: %s\n' "$*" >&2; exit 1; }

case "$(uname -s)" in
    Darwin) os=darwin ;;
    Linux) os=linux ;;
    *) die "unsupported operating system: $(uname -s)" ;;
esac

case "$(uname -m)" in
    x86_64|amd64) arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) die "unsupported architecture: $(uname -m)" ;;
esac

if [ "$VERSION" = latest ]; then
    latest_url=$(curl -fsSL -o /dev/null -w '%{url_effective}' "https://github.com/${REPO}/releases/latest")
    VERSION=${latest_url##*/}
    [ -n "$VERSION" ] || die "could not resolve the latest release"
fi

archive="mitosis-${os}-${arch}.tar.gz"
base_url="https://github.com/${REPO}/releases/download/${VERSION}"
tmp_dir=$(mktemp -d)
trap 'rm -rf "$tmp_dir"' EXIT INT TERM

log "downloading ${REPO} ${VERSION} for ${os}/${arch}"
curl -fsSL "${base_url}/${archive}" -o "${tmp_dir}/${archive}"
curl -fsSL "${base_url}/checksums.txt" -o "${tmp_dir}/checksums.txt"

expected=$(awk -v name="$archive" '$2 == name { print $1; exit }' "${tmp_dir}/checksums.txt")
[ -n "$expected" ] || die "release checksum for ${archive} was not found"

if command -v sha256sum >/dev/null 2>&1; then
    actual=$(sha256sum "${tmp_dir}/${archive}" | awk '{print $1}')
elif command -v shasum >/dev/null 2>&1; then
    actual=$(shasum -a 256 "${tmp_dir}/${archive}" | awk '{print $1}')
else
    die "sha256sum or shasum is required"
fi
[ "$actual" = "$expected" ] || die "checksum mismatch for ${archive}"

tar -xzf "${tmp_dir}/${archive}" -C "$tmp_dir"
[ -x "${tmp_dir}/mitosis" ] || die "release archive did not contain the mitosis binary"

if [ ! -d "$INSTALL_DIR" ] || [ ! -w "$INSTALL_DIR" ]; then
    INSTALL_DIR=${HOME}/.local/bin
    mkdir -p "$INSTALL_DIR"
fi
install -m 0755 "${tmp_dir}/mitosis" "${INSTALL_DIR}/mitosis"
log "installed ${VERSION} to ${INSTALL_DIR}/mitosis"
