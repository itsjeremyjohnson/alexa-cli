#!/usr/bin/env bash
# Install the Homebrew formula from a tarball of HEAD in a throwaway local
# tap, run its test, then uninstall it and remove the tap.
#
# It needs Homebrew and Go, and touches no GitHub resource. It refuses to
# run when an alexa formula is already installed, so it never removes yours.
# HOMEBREW_NO_AUTOREMOVE keeps the uninstall from also removing other
# formulae that nothing depends on; without it, one run removed three.
set -euo pipefail
cd "$(dirname "$0")/.."

export HOMEBREW_NO_AUTO_UPDATE=1 HOMEBREW_NO_INSTALL_UPGRADE=1 \
	HOMEBREW_NO_INSTALL_CLEANUP=1 HOMEBREW_NO_AUTOREMOVE=1 HOMEBREW_NO_ANALYTICS=1

if brew list --formula alexa >/dev/null 2>&1; then
	echo "formula-check: an alexa formula is already installed; uninstall it first" >&2
	exit 1
fi

tag="${1:-v0.0.0}"
tap="local/alexa-formula-check"
tmp="$(mktemp -d)"
cleanup() {
	brew uninstall --formula "$tap/alexa" >/dev/null 2>&1 || true
	brew untap "$tap" >/dev/null 2>&1 || true
	rm -rf "$tmp"
}
trap cleanup EXIT

git archive --format=tar.gz --prefix="alexa-cli-${tag#v}/" -o "$tmp/src.tar.gz" HEAD
brew tap-new --no-git "$tap" >/dev/null
scripts/formula.sh "$tag" "file://$tmp/src.tar.gz" >"$(brew --repo "$tap")/Formula/alexa.rb"
brew style "$tap/alexa"
brew install --build-from-source "$tap/alexa"
brew test "$tap/alexa"
"$(brew --prefix)/opt/alexa/bin/alexa" version
