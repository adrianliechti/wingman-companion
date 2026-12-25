#!/bin/sh
set -eu

name='Wingman Companion Local Development'
requirement='identifier "com.adrianliechti.wingman"'

# Only the explicit setup task can create a key. A build must never rotate it.
if [ "${1:-}" = --setup ]; then
  if /usr/bin/security find-certificate -c "$name" >/dev/null 2>&1; then
    echo "Keeping the existing $name certificate."
    exit 0
  fi

  umask 077
  work=$(mktemp -d)
  trap 'rm -rf "$work"' EXIT
  password=$(/usr/bin/openssl rand -hex 32)
  /usr/bin/openssl req -x509 -newkey rsa:3072 -sha256 -days 3650 -passout "pass:$password" \
    -subj "/CN=$name" -keyout "$work/key.pem" -out "$work/cert.pem" \
    -addext 'basicConstraints=critical,CA:FALSE' \
    -addext 'keyUsage=critical,digitalSignature' -addext 'extendedKeyUsage=critical,codeSigning'
  /usr/bin/openssl pkcs12 -export -name "$name" -passin "pass:$password" -passout "pass:$password" \
    -inkey "$work/key.pem" -in "$work/cert.pem" -out "$work/identity.p12"
  /usr/bin/security import "$work/identity.p12" -P "$password" -x -T /usr/bin/codesign
  exit 0
fi

bundle=${1:?expected a Wingman.app bundle}
/usr/bin/codesign --verify --strict -R="$requirement" "$bundle"
case "${2:-development}" in
  release)
    # Publishing always requires the certificate pinned by the cask.
    identity=$(cat "$(dirname "$0")/macos-release-identity")
    ;;
  development|snapshot)
    identity=${WINGMAN_MACOS_IDENTITY:-}
    if [ -z "$identity" ]; then
      # The local self-signed identity is omitted by find-identity -v.
      identities=$(/usr/bin/security find-identity -p codesigning)
      identity=$(printf '%s\n' "$identities" | awk -F'"' -v name="$name" '
        $2 == name { split($1, fields, " "); print fields[2] }
      ' | sort -u)
    fi
    if [ -z "$identity" ]; then
      if /usr/bin/security find-certificate -c "$name" >/dev/null 2>&1; then
        echo "Cannot access the private key for $name. Check Keychain Access." >&2
        exit 1
      fi
      echo "Using ad hoc signing. Run 'task setup:signing' once for stable local signing." >&2
      exit 0
    fi
    ;;
  *) echo "Expected development, snapshot or release." >&2; exit 1 ;;
esac

case "$identity" in
  *[!0-9a-fA-F]*|'') echo "Expected a single macOS signing certificate fingerprint." >&2; exit 1 ;;
esac
if [ "${#identity}" != 40 ]; then
  echo "Expected a 40-character macOS signing certificate fingerprint." >&2
  exit 1
fi

/usr/bin/codesign --force --sign "$identity" "$bundle"
/usr/bin/codesign --verify --strict -R="$requirement and certificate leaf = H\"$identity\"" "$bundle"
