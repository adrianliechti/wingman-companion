#!/usr/bin/env bash
# Render a manifest beside a release ZIP. Only GoReleaser passes --publish.
set -euo pipefail

archive=${1:?usage: package.sh <archive> [--publish <tag>]}
file=${archive##*/}
dist=$(dirname "$archive")
name=wingman-companion
homepage=https://github.com/adrianliechti/wingman-companion
bundle=com.adrianliechti.wingman
version=${file#"$name"_}
version=${version%%_*}
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+([-+][A-Za-z0-9.+-]+)?$ ]] || {
  echo "Invalid archive version in $file" >&2
  exit 1
}

prefix=v
if (( $# > 1 )); then
  if [[ $# != 3 || $2 != --publish || $version == *SNAPSHOT* || $version == *-dirty ]]; then
    echo "Refusing to publish $file" >&2
    exit 1
  fi
  case "$3" in
    "v$version") ;;
    "$version") prefix= ;;
    *) echo "Tag $3 does not match $file" >&2; exit 1 ;;
  esac
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
hash=$(shasum -a 256 "$archive" | awk '{print $1}')
if ! grep -Fqx "$hash  $file" "$dist/${name}_checksums.txt"; then
  echo "$file does not match the GoReleaser checksum" >&2
  exit 1
fi
case "$file" in
  "$name"_"$version"_macOS_arm64.zip)
    repo=homebrew-tap
    manifest=Casks/$name.rb
    mkdir -p "$dist/Casks"
    /usr/bin/ditto -x -k "$archive" "$work"
    pin=$(cat "$(dirname "$0")/macos-release-identity")
    [[ "$pin" =~ ^[0-9a-fA-F]{40}$ ]] || exit 1
    identifier="identifier \"$bundle\""
    requirement="$identifier and certificate leaf = H\"$pin\""
    # Local snapshots may use a development identity. The cask requires the release key.
    if [[ $version == *-SNAPSHOT-* ]]; then
      /usr/bin/codesign --verify --strict -R="$identifier" "$work/Wingman.app"
    else
      /usr/bin/codesign --verify --strict -R="$requirement" "$work/Wingman.app"
    fi
    contents="$work/Wingman.app/Contents"
    lipo -verify_arch arm64 "$contents/MacOS/Wingman"
    if [[ $(plutil -extract CFBundleVersion raw "$contents/Info.plist") != "${version%%[-+]*}" ]]; then
      echo "Wingman.app version does not match $file" >&2
      exit 1
    fi
    if [[ $(plutil -extract LSMinimumSystemVersion raw "$contents/Info.plist") != 26.0 ]]; then
      echo "Wingman.app deployment target does not match the Tahoe cask" >&2
      exit 1
    fi
    cat > "$dist/$manifest" <<EOF
cask "$name" do
  version "$version"
  sha256 "$hash"

  url "$homepage/releases/download/${prefix}#{version}/${name}_#{version}_macOS_arm64.zip"
  name "Wingman"
  desc "Run local models and connect cloud providers through one API"
  homepage "$homepage"

  livecheck do
    url :url
    strategy :github_latest
  end

  depends_on arch: :arm64
  depends_on macos: :tahoe

  app "Wingman.app"

  # Only remove quarantine from the installed app after verifying the pinned signer.
  postflight_steps do
    run "/usr/bin/codesign",
        args: ["--verify", "--strict", '-R=$requirement', "{{appdir}}/Wingman.app"]
    run "/usr/bin/xattr", args: ["-dr", "com.apple.quarantine", "{{appdir}}/Wingman.app"]
  end

  uninstall quit: "$bundle"

  zap trash: [
    "~/Library/Caches/$bundle",
    "~/Library/HTTPStorages/$bundle",
    "~/Library/Saved Application State/$bundle.savedState",
    "~/Library/WebKit/$bundle",
  ]
end
EOF
    ;;
  "$name"_"$version"_Windows_x86_64.zip)
    repo=scoop-bucket
    manifest=$name.json
    [[ $(unzip -Z1 "$archive") == Wingman.exe ]] || {
      echo "Expected Wingman.exe at the root of $file" >&2
      exit 1
    }
    unzip -q "$archive" -d "$work"
    if [[ $(file -b "$work/Wingman.exe") != 'PE32+ executable (GUI)'*x86-64* ]]; then
      echo "Expected an x64 Windows desktop executable in $file" >&2
      exit 1
    fi
    cat > "$dist/$manifest" <<EOF
{
  "version": "$version",
  "description": "Run local models and connect cloud providers through one API",
  "homepage": "$homepage",
  "license": "Unknown",
  "architecture": {
    "64bit": {
      "url": "$homepage/releases/download/$prefix$version/$file",
      "hash": "$hash"
    }
  },
  "shortcuts": [["Wingman.exe", "Wingman"]]
}
EOF
    ;;
  *) echo "Unexpected archive $file" >&2; exit 1 ;;
esac

echo "Wrote $dist/$manifest"
if [[ ${2:-} != --publish ]]; then
  exit 0
fi

# Keep the token out of command arguments, logs and the temporary Git config.
if [[ -z ${GITHUB_TOKEN:-} ]]; then
  echo "GITHUB_TOKEN is required for publishing" >&2
  exit 1
fi
export GIT_ASKPASS="$work/askpass" GIT_TERMINAL_PROMPT=0
printf '%s\n' '#!/bin/sh' 'printf "%s\n" "$GITHUB_TOKEN"' > "$GIT_ASKPASS"
chmod 700 "$GIT_ASKPASS"
git -c credential.helper= clone --depth 1 "https://x-access-token@github.com/adrianliechti/$repo.git" "$work/repo"
mkdir -p "$work/repo/$(dirname "$manifest")"
cp "$dist/$manifest" "$work/repo/$manifest"
cd "$work/repo"
git add -- "$manifest"
if git diff --cached --quiet; then
  echo "$repo/$manifest is already current"
  exit 0
fi
git -c user.name="Adrian Liechti" -c user.email="adrian@localhost" commit -m "$name $version"
git -c credential.helper= push origin HEAD
