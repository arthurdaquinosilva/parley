#!/bin/sh
# formula.sh VERSION: print the Homebrew formula for release VERSION
# (v1.2.3), from dist/SHA256SUMS and this checkout's man page. Run it with
# the release's tag checked out, after `make dist`.
set -eu
v=$1
case $v in
	v[0-9]*-*|*[!v0-9.]*) echo "formula.sh: $v is not a release: check out its tag" >&2; exit 1 ;;
	v[0-9]*) ;;
	*) echo "formula.sh: $v is not a release: check out its tag" >&2; exit 1 ;;
esac
repo=https://github.com/arthurdaquinosilva/parley
sum() {
	s=$(awk -v f="parley-$1" '$2 == f { print $1 }' dist/SHA256SUMS)
	[ -n "$s" ] || { echo "formula.sh: no checksum for $1 in dist/SHA256SUMS" >&2; exit 1; }
	echo "$s"
}
da=$(sum darwin-arm64) di=$(sum darwin-amd64) la=$(sum linux-arm64) li=$(sum linux-amd64)
man=$(shasum -a 256 docs/parley.1 | cut -d' ' -f1)
cat <<END
# parley: send a request, see the response, and why it was slow or wrong.
# $repo
class Parley < Formula
  desc "Terminal HTTP client that sends requests and explains the responses"
  homepage "$repo"
  license "MIT"

  on_macos do
    on_arm do
      url "$repo/releases/download/$v/parley-darwin-arm64"
      sha256 "$da"
    end
    on_intel do
      url "$repo/releases/download/$v/parley-darwin-amd64"
      sha256 "$di"
    end
  end

  on_linux do
    on_arm do
      url "$repo/releases/download/$v/parley-linux-arm64"
      sha256 "$la"
    end
    on_intel do
      url "$repo/releases/download/$v/parley-linux-amd64"
      sha256 "$li"
    end
  end

  resource "man" do
    url "https://raw.githubusercontent.com/arthurdaquinosilva/parley/$v/docs/parley.1"
    sha256 "$man"
  end

  def install
    bin.install Dir["parley-*"].first => "parley"
    chmod 0755, bin/"parley"
    generate_completions_from_executable(bin/"parley", "completion")
    resource("man").stage { man1.install "parley.1" }
  end

  test do
    assert_match "parley v#{version}", shell_output("#{bin}/parley --version")
    assert_match "complete", shell_output("#{bin}/parley completion bash")
  end
end
END
