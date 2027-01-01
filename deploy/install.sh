#!/bin/sh
# Install or upgrade the Plost single-user binary (and matching OpenDB library)
# from GitHub Releases, verifying SHA256SUMS.txt before replacing files.
#
# Usage:
#   sh deploy/install.sh
#   PLOST_VERSION=v1.0.0 PLOST_INSTALL_DIR=/usr/local/bin sh deploy/install.sh
set -eu

REPO="${PLOST_REPO:-plost-dev/plost}"
VERSION="${PLOST_VERSION:-latest}"
INSTALL_DIR="${PLOST_INSTALL_DIR:-/usr/local/bin}"
SKIP_OPENDB="${PLOST_SKIP_OPENDB:-0}"

os="$(uname -s | tr '[:upper:]' '[:lower:]')"
arch="$(uname -m)"
case "$os" in
  linux|darwin) ;;
  *) echo "Unsupported OS: $os" >&2; exit 1 ;;
esac
case "$arch" in
  x86_64|amd64) arch="amd64" ;;
  arm64|aarch64) arch="arm64" ;;
  *) echo "Unsupported architecture: $arch" >&2; exit 1 ;;
esac

if [ "$os" = "darwin" ] && [ "$arch" = "amd64" ]; then
  echo "Prebuilt darwin/amd64 binaries are not published; build from source." >&2
  exit 1
fi

if [ "$VERSION" = "latest" ]; then
  BASE_URL="https://github.com/${REPO}/releases/latest/download"
else
  BASE_URL="https://github.com/${REPO}/releases/download/${VERSION}"
fi

bin_asset="plost-${os}-${arch}"
if [ "$os" = "darwin" ]; then
  lib_name="libopendb_ffi.dylib"
else
  lib_name="libopendb_ffi.so"
fi
lib_asset="libopendb_ffi-${os}-${arch}.${lib_name##*.}"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT INT TERM

fetch() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL -o "$2" "$1"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$2" "$1"
  else
    echo "Neither curl nor wget is installed." >&2
    exit 1
  fi
}

verify_sha256() {
  file="$1"
  expected="$2"
  if command -v sha256sum >/dev/null 2>&1; then
    actual="$(sha256sum "$file" | awk '{print $1}')"
  elif command -v shasum >/dev/null 2>&1; then
    actual="$(shasum -a 256 "$file" | awk '{print $1}')"
  else
    echo "Neither sha256sum nor shasum is installed." >&2
    exit 1
  fi
  if [ "$actual" != "$expected" ]; then
    echo "Checksum mismatch for $(basename "$file")" >&2
    exit 1
  fi
}

checksum_for() {
  awk -v name="$1" '$2 == name || $2 == "*"name {print $1; exit}' "${tmp}/SHA256SUMS.txt"
}

echo "Downloading checksums from ${BASE_URL}..."
fetch "${BASE_URL}/SHA256SUMS.txt" "${tmp}/SHA256SUMS.txt"

bin_sum="$(checksum_for "$bin_asset")"
[ -n "$bin_sum" ] || { echo "Missing checksum entry for ${bin_asset}" >&2; exit 1; }
echo "Downloading ${bin_asset}..."
fetch "${BASE_URL}/${bin_asset}" "${tmp}/${bin_asset}"
verify_sha256 "${tmp}/${bin_asset}" "$bin_sum"

install_lib=0
if [ "$SKIP_OPENDB" != "1" ]; then
  lib_sum="$(checksum_for "$lib_asset")"
  if [ -n "$lib_sum" ]; then
    echo "Downloading ${lib_asset}..."
    fetch "${BASE_URL}/${lib_asset}" "${tmp}/${lib_asset}"
    verify_sha256 "${tmp}/${lib_asset}" "$lib_sum"
    install_lib=1
  fi
fi

mkdir -p "$INSTALL_DIR"
cp "${tmp}/${bin_asset}" "${INSTALL_DIR}/.plost.new.$$"
chmod 0755 "${INSTALL_DIR}/.plost.new.$$"
if [ "$install_lib" = "1" ]; then
  cp "${tmp}/${lib_asset}" "${INSTALL_DIR}/.${lib_name}.new.$$"
  chmod 0644 "${INSTALL_DIR}/.${lib_name}.new.$$"
  mv -f "${INSTALL_DIR}/.${lib_name}.new.$$" "${INSTALL_DIR}/${lib_name}"
fi
mv -f "${INSTALL_DIR}/.plost.new.$$" "${INSTALL_DIR}/plost"

echo "Installed Plost to ${INSTALL_DIR}/plost"
if [ "$install_lib" = "1" ]; then
  echo "Installed matching OpenDB library to ${INSTALL_DIR}/${lib_name}"
fi

if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet plost.service 2>/dev/null; then
  if [ "$(id -u)" -eq 0 ]; then
    systemctl restart plost.service
    echo "Restarted plost.service"
  else
    echo "Run 'sudo systemctl restart plost.service' to activate the new version."
  fi
fi
