#!/usr/bin/env bash
# Print a Homebrew formula that builds alexa from a tagged source tarball.
#
#   scripts/formula.sh v0.1.0 > Formula/alexa.rb
#   scripts/formula.sh v0.1.0 file:///tmp/alexa-cli-v0.1.0.tar.gz
#
# The first argument is the tag. The second is the tarball URL; it defaults
# to GitHub's archive of that tag. The script downloads the tarball once to
# compute its sha256. The formula builds from source with Go, so Gatekeeper
# never quarantines the binary.
set -euo pipefail

if [ $# -lt 1 ] || [ $# -gt 2 ]; then
	echo "usage: $0 TAG [TARBALL_URL]" >&2
	exit 2
fi
tag="$1"
case "$tag" in
v[0-9]*.[0-9]*.[0-9]*) ;;
*)
	echo "formula.sh: tag must look like v1.2.3, got $tag" >&2
	exit 2
	;;
esac
url="${2:-https://github.com/itsjeremyjohnson/alexa-cli/archive/refs/tags/$tag.tar.gz}"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
curl -fsSL -o "$tmp/src.tar.gz" "$url"
sha="$(shasum -a 256 "$tmp/src.tar.gz" | cut -d' ' -f1)"

cat <<FORMULA
class Alexa < Formula
  desc "Command-line tool for Alexa devices, room groups and routines"
  homepage "https://github.com/itsjeremyjohnson/alexa-cli"
  url "$url"
  version "${tag#v}"
  sha256 "$sha"

  depends_on "go" => :build

  def install
    # GOTOOLCHAIN=local builds with Homebrew's Go instead of downloading
    # the toolchain go.mod names; the build sandbox has no network.
    ENV["GOTOOLCHAIN"] = "local"
    ENV["CGO_ENABLED"] = "0"
    system "go", "build", *std_go_args(ldflags: "-s -w -X main.version=v#{version}"), "./cmd/alexa"
  end

  test do
    assert_match "alexa v#{version} ", shell_output("#{bin}/alexa version")
  end
end
FORMULA
