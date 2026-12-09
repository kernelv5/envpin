#!/bin/sh
# envpin installer for Linux and macOS.
#
#   curl -fsSL https://raw.githubusercontent.com/kernelv5/envpin/main/scripts/install.sh | sh
#
# Environment variables (all optional):
#   ENVPIN_VERSION        release to install, e.g. 1.0.0 or v1.0.0 (default: latest)
#   ENVPIN_INSTALL_DIR    where to put the binary (default: $HOME/.local/bin)
#   ENVPIN_NO_SERVER_RESTART  set to 1 to leave an installed, running server alone
#                          (by default it is stopped for the upgrade and started again)
#
# Test-only overrides (used by scripts/test-install.sh):
#   ENVPIN_DOWNLOAD_BASE  download base URL; files are fetched from <base>/<tag>/<file>
#                          (default: https://github.com/kernelv5/envpin/releases/download)
#   ENVPIN_API_URL        URL that returns the latest release JSON (default: GitHub API)
#
# The archive is checked against the release SHA-256 checksums before anything is
# installed. If cosign is on PATH, the checksums file is verified with cosign first.
# Any failure stops the script with a non-zero exit and leaves no binary behind.
set -eu

REPO="kernelv5/envpin"
API_URL=${ENVPIN_API_URL:-https://api.github.com/repos/${REPO}/releases/latest}
DEFAULT_DOWNLOAD_BASE="https://github.com/${REPO}/releases/download"
OIDC_ISSUER="https://token.actions.githubusercontent.com"

die() {
  printf 'install.sh: error: %s\n' "$*" >&2
  exit 1
}

info() {
  printf '%s\n' "$*"
}

# fetch URL DEST: download URL to the file DEST. HTTP errors fail the script.
# Real downloads are HTTPS only (no downgrade on redirect). Plain HTTP is accepted only
# when a test override (ENVPIN_DOWNLOAD_BASE / ENVPIN_API_URL) is set.
fetch() {
  case "$1" in
    https://*)
      if command -v curl >/dev/null 2>&1; then
        curl -fsSL --proto '=https' --tlsv1.2 -o "$2" "$1" || die "download failed: $1"
      else
        wget -q --https-only -O "$2" "$1" || die "download failed: $1"
      fi
      ;;
    http://*)
      if [ -z "${ENVPIN_DOWNLOAD_BASE:-}${ENVPIN_API_URL:-}" ]; then
        die "refusing a non-HTTPS download: $1"
      fi
      if command -v curl >/dev/null 2>&1; then
        curl -fsSL -o "$2" "$1" || die "download failed: $1"
      else
        wget -q -O "$2" "$1" || die "download failed: $1"
      fi
      ;;
    *)
      die "refusing an unsupported URL: $1"
      ;;
  esac
}

# sha256 FILE: print the SHA-256 hex digest of FILE (tool chosen in main).
sha256() {
  if [ "$SHA_TOOL" = "sha256sum" ]; then
    sha256sum "$1" | awk '{ print $1 }'
  else
    shasum -a 256 "$1" | awk '{ print $1 }'
  fi
}

main() {
  case "$(uname -s)" in
    Linux) OS=linux ;;
    Darwin) OS=darwin ;;
    *) die "unsupported operating system: $(uname -s). On Windows, use scripts/install.ps1." ;;
  esac

  case "$(uname -m)" in
    x86_64 | amd64) ARCH=amd64 ;;
    aarch64 | arm64) ARCH=arm64 ;;
    *) die "unsupported architecture: $(uname -m). envpin ships amd64 and arm64 builds." ;;
  esac

  if ! command -v curl >/dev/null 2>&1 && ! command -v wget >/dev/null 2>&1; then
    die "need curl or wget to download envpin"
  fi
  command -v tar >/dev/null 2>&1 || die "required command not found: tar"

  if command -v sha256sum >/dev/null 2>&1; then
    SHA_TOOL=sha256sum
  elif command -v shasum >/dev/null 2>&1; then
    SHA_TOOL=shasum
  else
    die "need sha256sum or shasum to verify the download; nothing was installed"
  fi

  # The temp dir is removed on every exit path: normal exit, errors, HUP/INT/TERM.
  tmp=""
  trap '[ -n "$tmp" ] && rm -rf "$tmp"' EXIT
  trap 'exit 1' HUP INT TERM
  tmp=$(mktemp -d "${TMPDIR:-/tmp}/envpin-install.XXXXXX") || die "could not create a temp dir"

  if [ -n "${ENVPIN_VERSION:-}" ]; then
    requested=$ENVPIN_VERSION
  else
    info "Looking up the latest envpin release..."
    fetch "$API_URL" "$tmp/latest.json"
    requested=$(sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$tmp/latest.json" | head -n 1)
    [ -n "$requested" ] || die "could not read tag_name from $API_URL"
  fi

  case "$requested" in
    v*) TAG=$requested ;;
    *) TAG=v$requested ;;
  esac
  VERSION=${TAG#v}
  case "$VERSION" in
    '' | *[!0-9A-Za-z.+-]*) die "invalid version: $requested" ;;
  esac

  base=${ENVPIN_DOWNLOAD_BASE:-$DEFAULT_DOWNLOAD_BASE}
  base=${base%/}
  url_base="$base/$TAG"
  ARCHIVE="envpin_${VERSION}_${OS}_${ARCH}.tar.gz"
  CHECKSUMS="envpin_${VERSION}_checksums.txt"

  info "Downloading envpin $TAG for $OS/$ARCH..."
  fetch "$url_base/$ARCHIVE" "$tmp/$ARCHIVE"
  fetch "$url_base/$CHECKSUMS" "$tmp/$CHECKSUMS"

  if command -v cosign >/dev/null 2>&1; then
    info "Verifying the checksums file signature with cosign..."
    fetch "$url_base/$CHECKSUMS.sig" "$tmp/$CHECKSUMS.sig"
    fetch "$url_base/$CHECKSUMS.pem" "$tmp/$CHECKSUMS.pem"
    # cosign's own output (including deprecation notes from newer versions) is shown
    # only when the check fails.
    if cosign_out=$(cosign verify-blob \
      --certificate "$tmp/$CHECKSUMS.pem" \
      --signature "$tmp/$CHECKSUMS.sig" \
      --certificate-identity-regexp "^https://github.com/${REPO}/\.github/workflows/.+@refs/tags/v.+$" \
      --certificate-oidc-issuer "$OIDC_ISSUER" \
      "$tmp/$CHECKSUMS" 2>&1); then
      info "Signature OK (cosign)."
    else
      printf '%s\n' "$cosign_out" >&2
      die "cosign signature check failed for $CHECKSUMS; nothing was installed"
    fi
  else
    info "Note: cosign not found, skipping the signature check. The SHA-256 check still runs."
  fi

  expected=$(awk -v f="$ARCHIVE" '{ name = $2; sub(/^\*/, "", name); if (name == f) { print $1; exit } }' "$tmp/$CHECKSUMS")
  [ -n "$expected" ] || die "no checksum for $ARCHIVE in $CHECKSUMS; nothing was installed"
  expected=$(printf '%s' "$expected" | tr 'A-F' 'a-f')
  case "$expected" in
    *[!0-9a-f]*) die "malformed checksum for $ARCHIVE in $CHECKSUMS; nothing was installed" ;;
  esac
  [ "${#expected}" -eq 64 ] || die "malformed checksum for $ARCHIVE in $CHECKSUMS; nothing was installed"

  actual=$(sha256 "$tmp/$ARCHIVE")
  if [ "$actual" != "$expected" ]; then
    die "SHA-256 mismatch for $ARCHIVE (expected $expected, got ${actual:-no digest}). The download may be corrupt or tampered with. Nothing was installed."
  fi
  info "SHA-256 checksum OK."

  mkdir "$tmp/extract"
  tar -xzf "$tmp/$ARCHIVE" -C "$tmp/extract" || die "could not extract $ARCHIVE; nothing was installed"
  [ -f "$tmp/extract/ep" ] || die "$ARCHIVE does not contain the ep binary; nothing was installed"

  dir=${ENVPIN_INSTALL_DIR:-$HOME/.local/bin}
  case "$dir" in
    /*) ;;
    *) dir="$PWD/$dir" ;;
  esac
  mkdir -p "$dir" || die "could not create install directory: $dir"
  # An installed server keeps running the old binary: stop it now, start it after the replace.
  restart=0
  if [ -x "$dir/ep" ] && [ "${ENVPIN_NO_SERVER_RESTART:-}" != 1 ]; then
    state=$("$dir/ep" server status </dev/null 2>/dev/null || true)
    case "$state" in
      *"Server:      running"*"Auto-start:  yes"*)
        info "Stopping the envpin server for the upgrade..."
        if "$dir/ep" server stop </dev/null >/dev/null 2>&1; then restart=1; fi
        ;;
    esac
  fi
  cp "$tmp/extract/ep" "$dir/envpin.tmp" || die "could not copy ep to $dir"
  chmod 755 "$dir/envpin.tmp"
  mv -f "$dir/envpin.tmp" "$dir/ep" || die "could not replace $dir/ep"
  if [ "$restart" = 1 ]; then
    info "Starting the envpin server again..."
    "$dir/ep" server start </dev/null || info "Could not start the server again. Run: ep server start"
  fi

  info ""
  info "envpin $TAG installed to $dir/ep"

  # Other copies of ep on the PATH would run instead of this one, or alongside it.
  others=''
  old_ifs=$IFS
  IFS=:
  for p in $PATH; do
    [ -n "$p" ] || continue
    [ "$p" = "$dir" ] && continue
    if [ -x "$p/ep" ] && [ ! -d "$p/ep" ] && [ "$p/ep" != "$dir/ep" ]; then
      case " $others " in *" $p/ep "*) ;; *) others="$others $p/ep" ;; esac
    fi
  done
  IFS=$old_ifs

  case ":$PATH:" in
    *":$dir:"*) on_path=1 ;;
    *) on_path=0 ;;
  esac

  if [ "$on_path" = 0 ]; then
    # The ~ is printed for the user to read, not expanded here.
    # shellcheck disable=SC2088
    case "${SHELL:-}" in
      */zsh) rc='~/.zshrc' ;;
      */bash) if [ "$OS" = darwin ]; then rc='~/.bash_profile'; else rc='~/.bashrc'; fi ;;
      *) rc='~/.profile' ;;
    esac
    info ""
    info "IMPORTANT: $dir is not on your PATH, so \"ep\" will not find this copy yet."
    info "Run this line once to fix it (it adds the folder to $rc only if it is missing),"
    info "then open a new terminal:"
    # shellcheck disable=SC2016 # $PATH and $HOME must stay literal in the printed line
    printf "  grep -qs '%s' %s || echo 'export PATH=\"%s:\$PATH\"' >> %s\n" "$dir" "$rc" "$dir" "$rc"
  fi

  if [ -n "$others" ]; then
    info ""
    info "IMPORTANT: another copy of ep is on your PATH:"
    for o in $others; do
      v=$("$o" show version </dev/null 2>/dev/null | sed -n 's/^Client: *//p' | head -n 1)
      info "  $o${v:+  ($v)}"
    done
    info "It can run instead of the copy just installed. Delete it, for example:"
    for o in $others; do info "  rm \"$o\""; done
    info "Check afterwards in a new terminal: which -a ep    (should list only $dir/ep)"
  fi

  cat <<'EOF'

Get started
===========
If "ep" is not found, open a new terminal first.

Step 1. Install and start the server

    ep server install

  It starts the server in the background and sets it to start automatically.
  It prints your admin token (epk_...) and the web UI password: copy the token.

Step 2. Connect and log in

    ep configure      # press Enter for host and port, then paste the admin token
    ep ping           # prints "status: ok" when everything works

Step 3. Store your first secret

    ep secret set DB_PASSWORD my-value --tag backend
    ep show

  Already have a .env file (lines like API_KEY=value)? Import it all at once:
    ep import .env --tag backend

Step 4. Turn on "ep load" for your shell  (once)

  Find out which shell you use:

    echo $0

  Then run the ONE line that matches. It adds the ep line to your shell's
  startup file, only if it is not there yet.

  zsh or -zsh (the default on macOS):
    grep -qs 'ep shell init' ~/.zshrc || echo 'eval "$(ep shell init zsh)"' >> ~/.zshrc

  bash or -bash, on Linux:
    grep -qs 'ep shell init' ~/.bashrc || echo 'eval "$(ep shell init bash)"' >> ~/.bashrc

  bash or -bash, on macOS:
    grep -qs 'ep shell init' ~/.bash_profile || echo 'eval "$(ep shell init bash)"' >> ~/.bash_profile

  Close the terminal and open a new one. Then this puts the secret into
  your current shell:
    ep load --tag backend      # prints: Loaded 1 secret from workspace "default".

Good to know
  - Web UI:  http://127.0.0.1:7700  (user "admin" and the web password from step 1)
  - Check the server:            ep server status
  - Upgrade later:               ep upgrade
  - Lost the token or password:  ep server reset-admin
  - Guide:   https://github.com/kernelv5/envpin/blob/main/docs/install.md
EOF
}

main "$@"
