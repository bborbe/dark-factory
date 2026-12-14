#!/bin/sh
# Sign one Darwin binary before GoReleaser archives it.
#
# Runs as a build hook (`builds[].hooks.post`), once per build target, so the
# archive holds signed bytes and the checksums and the Homebrew cask hash are
# computed from that archive. Signing after archiving would produce a signature
# no cask installs.
#
# The identity is the self-signed `bborbe local codesign` certificate in this
# Mac's login keychain: the release runs locally because this repo is public, and
# the signing key is never stored in its GitHub secrets. There is deliberately no
# --options runtime and no --timestamp — both are Developer ID / notarization
# flags, and a self-signed certificate has no Apple timestamp authority. The
# identifier is fixed and carries no version or architecture, so TCC's
# certificate-leaf designated requirement is identical across releases.
#
#   $1  GoReleaser target, e.g. darwin_arm64 (every linux_* target exits 0 unsigned)
#   $2  path to the built binary
#   $3  code-signing identifier, e.g. de.bborbe.dark-factory
set -eu
case "$1" in darwin_*) ;; *) exit 0 ;; esac
: "${CODESIGN_IDENTITY:?Missing CODESIGN_IDENTITY — the release code-signing identity}"
: "${3:?Missing identifier — pass the fixed reverse-DNS identifier as argument 3}"
bin=$2
codesign --force --sign "$CODESIGN_IDENTITY" --identifier "$3" "$bin"
codesign --verify --strict --verbose=2 "$bin"
codesign -d -r- "$bin"
