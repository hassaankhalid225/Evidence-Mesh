#!/usr/bin/env bash
# PDF/A-2b conformance check of EvidenceMesh PDFs with veraPDF (ADR-0019).
#
#   scripts/verapdf.sh FILE.pdf...        install veraPDF if needed, then validate every file
#
# veraPDF is the PDF/A validator of the veraPDF consortium (https://verapdf.org). This script
# installs its official release, pinned by version and SHA-256, and checks the release's OpenPGP
# signature against the veraPDF signing key committed in tools/verapdf/:
#   release   https://software.verapdf.org/releases/1.30/verapdf-greenfield-1.30.4-installer.zip
#             (listed 2026-11-09 in https://software.verapdf.org/releases/1.30/, accessed 2026-12-16)
#   SHA-256   computed on 2026-12-16 from that download, whose signature verified with the key below
#   key       https://software.verapdf.org/keys/KEY (accessed 2026-12-16), fingerprint
#             13DD 102B 4DD6 9354 D12D E5A8 3184 8632 78B1 7FE7 as published on
#             https://docs.verapdf.org/install/ (accessed 2026-12-16); it expires on 2027-07-20.
# It needs Java (veraPDF 1.30.4 was run here with OpenJDK 21), curl, unzip and, for the signature
# check, gpg. Without gpg only the SHA-256 is checked, unless VERAPDF_REQUIRE_SIGNATURE=1 (CI).
#
# Every file must pass the PDF/A-2b profile; the script exits 1 otherwise and prints the failed
# rules. VERAPDF_HOME sets the install directory (default: .em/tools/verapdf-<version>).
set -euo pipefail
[[ $# -gt 0 ]] || { echo "usage: scripts/verapdf.sh FILE.pdf..." >&2; exit 2; }
files=()
for f in "$@"; do
  [[ -f "$f" ]] || { echo "$f: no such file" >&2; exit 2; }
  files+=("$(cd "$(dirname "$f")" && pwd)/$(basename "$f")") # absolute: the script changes directory
done
set -- "${files[@]}"
cd "$(dirname "$0")/.."

VERSION=1.30.4
SHA256=04415ef3f149526a3048b9889723e81320ddf013bd891bcc7f0f297f3eadcc23
FPR=13DD102B4DD69354D12DE5A83184863278B17FE7
URL=https://software.verapdf.org/releases/1.30/verapdf-greenfield-$VERSION-installer.zip
HOME_DIR=${VERAPDF_HOME:-$PWD/.em/tools/verapdf-$VERSION}

sha256() { if command -v sha256sum >/dev/null; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1; }

install() {
  local tmp
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' RETURN
  echo "veraPDF $VERSION: downloading $URL"
  curl -fsSL --retry 3 -o "$tmp/installer.zip" "$URL"
  curl -fsSL --retry 3 -o "$tmp/installer.zip.asc" "$URL.asc"
  local got
  got=$(sha256 "$tmp/installer.zip")
  [[ "$got" == "$SHA256" ]] || { echo "veraPDF installer SHA-256 $got, want $SHA256" >&2; exit 1; }
  echo "SHA-256 matches the pinned value"
  if command -v gpg >/dev/null; then
    # A throw-away keyring holding only the committed veraPDF key; the signature must be a valid
    # signature by exactly that fingerprint (VALIDSIG is printed for a correct signature even after
    # the key has expired, when gpg reports EXPKEYSIG instead of GOODSIG).
    mkdir -m 700 "$tmp/gnupg"
    gpg --batch --quiet --homedir "$tmp/gnupg" --import tools/verapdf/verapdf-signing-key.asc 2>/dev/null
    gpg --batch --homedir "$tmp/gnupg" --status-fd 1 --verify "$tmp/installer.zip.asc" "$tmp/installer.zip" 2>/dev/null \
      | grep -q "^\[GNUPG:\] VALIDSIG $FPR " || { echo "veraPDF installer: no valid signature by $FPR" >&2; exit 1; }
    echo "OpenPGP signature verified (key $FPR)"
  elif [[ "${VERAPDF_REQUIRE_SIGNATURE:-}" == 1 ]]; then
    echo "gpg is not installed and VERAPDF_REQUIRE_SIGNATURE=1" >&2
    exit 1
  else
    echo "gpg not installed: OpenPGP signature not checked (the pinned SHA-256 was)"
  fi
  unzip -q "$tmp/installer.zip" -d "$tmp/unzipped"
  # Unattended installation of the command-line application only (docs.verapdf.org/install,
  # "Automated installation").
  cat >"$tmp/auto-install.xml" <<EOF
<AutomatedInstallation langpack="eng">
  <com.izforge.izpack.panels.htmlhello.HTMLHelloPanel id="welcome"/>
  <com.izforge.izpack.panels.target.TargetPanel id="install_dir"><installpath>$HOME_DIR</installpath></com.izforge.izpack.panels.target.TargetPanel>
  <com.izforge.izpack.panels.packs.PacksPanel id="sdk_pack_select">
    <pack index="0" name="veraPDF GUI" selected="false"/>
    <pack index="1" name="veraPDF CLI" selected="true"/>
    <pack index="2" name="veraPDF Documentation" selected="false"/>
    <pack index="3" name="veraPDF Sample Plugins" selected="false"/>
  </com.izforge.izpack.panels.packs.PacksPanel>
  <com.izforge.izpack.panels.install.InstallPanel id="install"/>
  <com.izforge.izpack.panels.finish.FinishPanel id="finish"/>
</AutomatedInstallation>
EOF
  java -jar "$tmp/unzipped/verapdf-greenfield-$VERSION/verapdf-izpack-installer-$VERSION.jar" "$tmp/auto-install.xml" >/dev/null
}

if [[ ! -x "$HOME_DIR/verapdf" ]] || ! "$HOME_DIR/verapdf" --version 2>/dev/null | grep -q "^veraPDF $VERSION\$"; then
  install
fi
"$HOME_DIR/verapdf" --version 2>/dev/null | sed -n 1p

# --flavour 2b forces the PDF/A-2b profile, whatever the file declares; the XMP declaration itself
# is checked by the profile (and by internal/report/pdf TestPDFAParts).
status=0
out=$("$HOME_DIR/verapdf" --flavour 2b --format text "$@" 2>/dev/null) || status=$?
echo "$out"
pass=$(grep -c '^PASS .* 2b$' <<<"$out" || true)
if [[ $status -ne 0 || $pass -ne $# ]]; then
  echo "veraPDF: $pass of $# file(s) conform to PDF/A-2b; details of the failed rules:" >&2
  "$HOME_DIR/verapdf" --flavour 2b --format text -v "$@" 2>/dev/null | grep -v '^PASS' >&2 || true
  exit 1
fi
echo "veraPDF: all $# file(s) conform to PDF/A-2b"
