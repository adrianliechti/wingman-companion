#!/bin/sh
set -eu

version=${1:?missing bundle version}
out=app/build/package
bundle="$out/Wingman.app"

build_app_bundle() {
  go tool appbundle -package ./app -out "$out" -version "$version" \
    -name Wingman -id com.adrianliechti.wingman -company "Adrian Liechti" \
    -description "Wingman - Local and cloud models behind one API" \
    -microphone "Record speech in Chat to transcribe it with your selected model." \
    -copyright "© Adrian Liechti" "$@"
}

build_app_bundle -os darwin -arch arm64 -minos 26.0
case "${2:?expected snapshot or release}" in
  snapshot) ;; # appbundle already signed the local build ad hoc.
  release)
    identity=$(cat scripts/macos-release-identity)
    if ! printf '%s\n' "$identity" | grep -Eq '^[0-9A-Fa-f]{40}$'; then
      echo "Invalid signing fingerprint in scripts/macos-release-identity" >&2
      exit 1
    fi
    /usr/bin/codesign --force --sign "$identity" "$bundle"
    ;;
  *) exit 1 ;;
esac
/usr/bin/codesign --verify --strict "$bundle"
build_app_bundle -os windows -arch amd64
