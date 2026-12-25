#!/bin/sh
set -eu

version=${1:?missing bundle version}
case "${2:-}" in
  snapshot|release) ;;
  *) echo "Expected snapshot or release." >&2; exit 1 ;;
esac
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
./scripts/sign-macos.sh "$bundle" "$2"
build_app_bundle -os windows -arch amd64
