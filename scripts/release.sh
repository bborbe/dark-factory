#!/bin/sh
# Cut a release on this Mac.
#
# The Darwin binary must be signed with the login-keychain identity after its
# last modification and before archiving, and this repo is public — so the signing
# key is never stored in its GitHub secrets, and the CI release workflow is gone.
# The release watcher still owns the tag and the Release object (`.maintainer.yaml`
# `release.autoRelease: true`); this script attaches the signed assets to it and
# pushes the cask.
#
# Both tokens come from `gh auth token`, so no second credential is stored anywhere.
#
#   ./scripts/release.sh             # real release: upload assets + push the cask
#   ./scripts/release.sh --snapshot  # build and sign every target, publish nothing
set -eu
# The fingerprint, not the common name: a side keychain or a second certificate
# with the same CN makes `codesign -s "bborbe local codesign"` fail as `ambiguous`,
# and only the 40-character SHA-1 names exactly the trusted identity.
: "${CODESIGN_IDENTITY:=21185E9CA24A1E2B84DF37409BEF57F160CDDE60}"
if ! security find-identity -v -p codesigning "$HOME/Library/Keychains/login.keychain-db" \
     | grep -qF "$CODESIGN_IDENTITY"; then
  echo "codesign identity '$CODESIGN_IDENTITY' is not a valid identity in the login keychain — refusing to build an unsigned release" >&2
  exit 1
fi
if [ "${1:-}" = "--snapshot" ]; then
  exec env CODESIGN_IDENTITY="$CODESIGN_IDENTITY" goreleaser release --snapshot --clean
fi
if [ -z "$(git tag --points-at HEAD)" ]; then
  echo "HEAD is not tagged — the release watcher publishes the tag; run this on the tagged commit" >&2
  exit 1
fi
token="$(gh auth token)"
exec env GITHUB_TOKEN="$token" HOMEBREW_TAP_TOKEN="$token" \
  CODESIGN_IDENTITY="$CODESIGN_IDENTITY" goreleaser release --clean
