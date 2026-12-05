#!/usr/bin/env bash
# Validate every ESPHome example profile, and optionally compile one, in an
# isolated copy of esphome/ that never contains the user's secrets.yaml or
# build cache. Requires the esphome command and openssl.
#
# Usage: scripts/check-esphome.sh [--compile <profile>]
set -euo pipefail

readonly CONFIGS=(
  hvv-display.yaml
  hvv-cyd.yaml
  hvv-cyd-ha.yaml
  hvv-s3-ili9488.yaml
  hvv-direct.yaml
  hvv-jc3248w535.yaml
)

usage() {
  echo "Usage: $0 [--compile <profile>]" >&2
  echo "Profiles: ${CONFIGS[*]}" >&2
  exit 2
}

firmware=""
case "$#" in
  0) ;;
  2)
    [[ "$1" == "--compile" ]] || usage
    firmware="$2"
    ;;
  *) usage ;;
esac

if [[ -n "${firmware}" ]]; then
  known=false
  for name in "${CONFIGS[@]}"; do
    if [[ "${name}" == "${firmware}" ]]; then
      known=true
    fi
  done
  if [[ "${known}" != true ]]; then
    echo "Unknown profile: ${firmware}" >&2
    usage
  fi
fi

for tool in esphome openssl tar; do
  if ! command -v "${tool}" >/dev/null; then
    echo "Missing required command: ${tool}" >&2
    exit 1
  fi
done

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
work="$(mktemp -d "${TMPDIR:-/tmp}/hvv-XXXXXX")"
trap 'rm -rf "${work}"' EXIT
target="${work}/esphome"

# Copy the profiles without ever reading the user's secrets or build cache.
tar -C "${root}" --exclude=.esphome --exclude=secrets.yaml -cf - esphome \
  | tar -C "${work}" -xf -

# Synthesize secrets from the example with a disposable API encryption key.
key="$(openssl rand -base64 32)"
sed "s|^api_encryption_key:.*|api_encryption_key: \"${key}\"|" \
  "${target}/secrets.example.yaml" >"${target}/secrets.yaml"
if [[ "$(grep -c '^api_encryption_key: "' "${target}/secrets.yaml")" != 1 ]]; then
  echo "secrets.example.yaml must contain exactly one api_encryption_key line" >&2
  exit 1
fi

# Provide a disposable TLS CA for validating the HTTPS firmware profile.
cat >"${work}/ca.cnf" <<'CNF'
[req]
distinguished_name = dn
x509_extensions = ext
prompt = no
[dn]
CN = HVV CI Test CA
[ext]
basicConstraints = critical,CA:TRUE
CNF
openssl ecparam -name prime256v1 -genkey -noout -out "${work}/ca.key"
openssl req -x509 -new -sha256 -days 1 -config "${work}/ca.cnf" \
  -key "${work}/ca.key" -out "${target}/backend-ca.pem"

for name in "${CONFIGS[@]}"; do
  esphome config "${target}/${name}" >/dev/null
done

if [[ -n "${firmware}" ]]; then
  esphome compile "${target}/${firmware}"
fi
