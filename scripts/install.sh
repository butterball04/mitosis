#!/bin/sh
# install.sh — download and install the mitosis binary from GitHub releases.
# POSIX sh compatible. Requires: curl, shasum or sha256sum.
#
# Environment variables:
#   GITHUB_TOKEN  (required) — GitHub personal access token for private repo access
#   VERSION       (optional) — release tag to install (default: "latest")
#
# Usage:
#   GITHUB_TOKEN=ghp_xxx ./scripts/install.sh
#   GITHUB_TOKEN=ghp_xxx VERSION=v0.2.0 ./scripts/install.sh

set -eu

REPO="butterball04/mitosis"
API_BASE="https://api.github.com/repos/${REPO}"

# ── Helpers ──────────────────────────────────────────────────────────────────

log()   { printf '[mitosis-install] %s\n' "$*"; }
die()   { printf '[mitosis-install] ERROR: %s\n' "$*" >&2; exit 1; }

# ── Require GITHUB_TOKEN ────────────────────────────────────────────────────

if [ -z "${GITHUB_TOKEN:-}" ]; then
    die "GITHUB_TOKEN environment variable is not set.
  This is required to download from the private GitHub repository.
  Create a token at https://github.com/settings/tokens with 'repo' scope, then run:
    GITHUB_TOKEN=ghp_xxx $0"
fi

AUTH_HEADER="Authorization: token ${GITHUB_TOKEN}"

# ── Detect OS and architecture ──────────────────────────────────────────────

detect_os() {
    case "$(uname -s)" in
        Darwin) echo "darwin" ;;
        Linux)  echo "linux" ;;
        *)      die "Unsupported operating system: $(uname -s). Only darwin (macOS) and linux are supported." ;;
    esac
}

detect_arch() {
    case "$(uname -m)" in
        x86_64)             echo "amd64" ;;
        amd64)              echo "amd64" ;;
        aarch64)            echo "arm64" ;;
        arm64)              echo "arm64" ;;
        *)                  die "Unsupported architecture: $(uname -m). Only amd64 and arm64 are supported." ;;
    esac
}

OS="$(detect_os)"
ARCH="$(detect_arch)"
log "Detected OS=${OS} ARCH=${ARCH}"

# ── Resolve version ─────────────────────────────────────────────────────────

VERSION="${VERSION:-latest}"

if [ "${VERSION}" = "latest" ]; then
    log "Resolving latest release tag..."
    VERSION="$(curl -fsSL -H "${AUTH_HEADER}" "${API_BASE}/releases/latest" \
        | grep '"tag_name"' | head -1 | sed 's/.*"tag_name": *"\([^"]*\)".*/\1/')"
    if [ -z "${VERSION}" ]; then
        die "Failed to resolve latest release tag. Check your GITHUB_TOKEN and that releases exist."
    fi
    log "Latest release: ${VERSION}"
fi

# ── Select checksum tool ────────────────────────────────────────────────────

if [ "${OS}" = "darwin" ]; then
    sha256_cmd() { shasum -a 256 "$1"; }
else
    sha256_cmd() { sha256sum "$1"; }
fi

# ── Create temp directory (cleaned up on exit) ──────────────────────────────

TMPDIR_INSTALL="$(mktemp -d)"
cleanup() { rm -rf "${TMPDIR_INSTALL}"; }
trap cleanup EXIT INT TERM

# ── Helper: download a release asset by name ────────────────────────────────
# For private repos we must use the GitHub API to locate the asset, then
# download it with the Accept: application/octet-stream header.

download_asset() {
    _asset_name="$1"
    _dest="$2"

    log "Looking up asset '${_asset_name}' for release ${VERSION}..."

    # Get the release metadata
    _release_json="$(curl -fsSL -H "${AUTH_HEADER}" "${API_BASE}/releases/tags/${VERSION}")"

    # Extract the asset ID for the requested file name.
    # We parse the JSON line-by-line looking for the matching name/id pair.
    _asset_id="$(printf '%s\n' "${_release_json}" \
        | tr ',' '\n' \
        | grep -A2 "\"name\": *\"${_asset_name}\"" \
        | grep '"id"' | head -1 \
        | sed 's/[^0-9]//g')"

    if [ -z "${_asset_id}" ]; then
        # Fallback: try a different JSON layout — assets array where id comes before name
        _asset_id="$(printf '%s\n' "${_release_json}" \
            | python3 -c "
import sys, json
data = json.load(sys.stdin)
for a in data.get('assets', []):
    if a['name'] == '${_asset_name}':
        print(a['id'])
        break
" 2>/dev/null || true)"
    fi

    if [ -z "${_asset_id}" ]; then
        die "Asset '${_asset_name}' not found in release ${VERSION}."
    fi

    log "Downloading asset ${_asset_name} (id=${_asset_id})..."
    curl -fsSL \
        -H "${AUTH_HEADER}" \
        -H "Accept: application/octet-stream" \
        -o "${_dest}" \
        "${API_BASE}/releases/assets/${_asset_id}"
}

# ── Download binary and checksums ───────────────────────────────────────────

BINARY_NAME="mitosis-${OS}-${ARCH}"
BINARY_PATH="${TMPDIR_INSTALL}/${BINARY_NAME}"
CHECKSUMS_PATH="${TMPDIR_INSTALL}/checksums.txt"

download_asset "${BINARY_NAME}" "${BINARY_PATH}"
download_asset "checksums.txt" "${CHECKSUMS_PATH}"

# ── Verify checksum ─────────────────────────────────────────────────────────

log "Verifying SHA256 checksum..."

EXPECTED="$(grep "${BINARY_NAME}" "${CHECKSUMS_PATH}" | awk '{print $1}')"
if [ -z "${EXPECTED}" ]; then
    die "No checksum entry found for '${BINARY_NAME}' in checksums.txt."
fi

ACTUAL="$(sha256_cmd "${BINARY_PATH}" | awk '{print $1}')"

if [ "${EXPECTED}" != "${ACTUAL}" ]; then
    die "Checksum mismatch for ${BINARY_NAME}:
  expected: ${EXPECTED}
  actual:   ${ACTUAL}
The downloaded binary may be corrupt or tampered with."
fi

log "Checksum verified OK."

# ── Install binary ──────────────────────────────────────────────────────────

INSTALL_DIR="/usr/local/bin"
if [ ! -d "${INSTALL_DIR}" ] || [ ! -w "${INSTALL_DIR}" ]; then
    INSTALL_DIR="${HOME}/.local/bin"
    mkdir -p "${INSTALL_DIR}"
    log "No write access to /usr/local/bin — installing to ${INSTALL_DIR}"
fi

DEST="${INSTALL_DIR}/mitosis"
cp "${BINARY_PATH}" "${DEST}"
chmod +x "${DEST}"

log "Installed mitosis ${VERSION} to ${DEST}"

# ── Verify installation ────────────────────────────────────────────────────

if command -v mitosis >/dev/null 2>&1; then
    log "mitosis is on PATH: $(command -v mitosis)"
else
    log "NOTE: ${INSTALL_DIR} may not be in your PATH. Add it with:"
    log "  export PATH=\"${INSTALL_DIR}:\$PATH\""
fi

log "Done."
