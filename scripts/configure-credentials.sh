#!/usr/bin/env bash
# Ask for the Geofox access data and store it as data/credentials.env.
#
# The file is made from credentials.example.env and is readable by its owner
# only. The password is read without echo, never appears in a command line and
# is written through a private temporary file that replaces the target in one
# step.
#
# Usage: scripts/configure-credentials.sh [--force]
set -Eeuo pipefail
umask 077

readonly PLACEHOLDER_PREFIX="REPLACE_WITH_"

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
readonly root
readonly template="${root}/credentials.example.env"
readonly data_dir="${root}/data"
readonly target="${data_dir}/credentials.env"

temp_file=""
geofox_user=""
geofox_password=""

cleanup() {
  if [[ -n "${temp_file}" ]]; then
    rm -f -- "${temp_file}"
  fi
}
trap cleanup EXIT

fail() {
  echo "Fehler: $*" >&2
  exit 1
}

usage() {
  cat <<'USAGE'
Verwendung: scripts/configure-credentials.sh [--force]

Fragt die Geofox Application-ID und das Passwort ab und speichert beides in
data/credentials.env, lesbar nur für den Eigentümer. Vorhandene vollständige
Zugangsdaten bleiben ohne --force unverändert.
USAGE
}

# stored_value prints the value that the backend would read for the key $1
# from the file $2: trimmed, with one pair of surrounding quotes removed. The
# last line that sets the key wins.
stored_value() {
  local key="$1" file="$2" line value=""
  while IFS= read -r line || [[ -n "${line}" ]]; do
    line="${line%$'\r'}"
    if [[ "${line}" != *=* ]]; then
      continue
    fi
    local name="${line%%=*}"
    name="${name#"${name%%[![:space:]]*}"}"
    name="${name%"${name##*[![:space:]]}"}"
    if [[ "${name}" != "${key}" ]]; then
      continue
    fi
    value="${line#*=}"
    value="${value#"${value%%[![:space:]]*}"}"
    value="${value%"${value##*[![:space:]]}"}"
    if [[ "${#value}" -ge 2 ]]; then
      local first="${value:0:1}" last="${value: -1}"
      if [[ "${first}" == "${last}" && ( "${first}" == '"' || "${first}" == "'" ) ]]; then
        value="${value:1:${#value}-2}"
      fi
    fi
  done <"${file}"
  printf '%s' "${value}"
}

# credentials_complete succeeds if the target holds a user and a password that
# are no longer the placeholders of the template.
credentials_complete() {
  [[ -f "${target}" ]] || return 1
  local key value
  for key in GEOFOX_USER GEOFOX_PASSWORD; do
    value="$(stored_value "${key}" "${target}")"
    if [[ -z "${value}" || "${value}" == "${PLACEHOLDER_PREFIX}"* ]]; then
      return 1
    fi
  done
}

# check_value fails unless the backend reads the value $2, called $1 in
# messages, back exactly as it was entered.
check_value() {
  local label="$1" value="$2"
  if [[ "${value}" == *$'\r'* || "${value}" == *$'\n'* ]]; then
    fail "${label} darf keinen Zeilenumbruch enthalten."
  fi
  if [[ "${value}" =~ ^[[:space:]] || "${value}" =~ [[:space:]]$ ]]; then
    fail "${label} darf nicht mit einem Leerzeichen beginnen oder enden."
  fi
  if [[ "${#value}" -ge 2 ]]; then
    local first="${value:0:1}" last="${value: -1}"
    if [[ "${first}" == "${last}" && ( "${first}" == '"' || "${first}" == "'" ) ]]; then
      fail "${label} darf nicht in Anführungszeichen eingeschlossen sein."
    fi
  fi
}

# prompt_nonempty asks with the prompt $2 until a value is entered and stores
# it in the variable named $1. The input is hidden if $3 is "true".
prompt_nonempty() {
  local variable_name="$1" prompt="$2" hidden="$3" value=""
  while [[ ! "${value}" =~ [^[:space:]] ]]; do
    if [[ "${hidden}" == "true" ]]; then
      IFS= read -r -s -p "${prompt}" value || fail "Eingabe wurde abgebrochen."
      echo >&2
    else
      IFS= read -r -p "${prompt}" value || fail "Eingabe wurde abgebrochen."
    fi
    if [[ ! "${value}" =~ [^[:space:]] ]]; then
      echo "Der Wert darf nicht leer sein." >&2
    fi
  done
  printf -v "${variable_name}" '%s' "${value}"
}

# write_credentials fills the template with the user $1 and the password $2
# and puts the result in place of the target.
write_credentials() {
  local user="$1" password="$2" line seen_user=0 seen_password=0
  temp_file="$(mktemp "${data_dir}/.credentials.env.XXXXXX")"
  while IFS= read -r line || [[ -n "${line}" ]]; do
    case "${line}" in
      GEOFOX_USER=*)
        printf 'GEOFOX_USER=%s\n' "${user}"
        seen_user=1
        ;;
      GEOFOX_PASSWORD=*)
        printf 'GEOFOX_PASSWORD=%s\n' "${password}"
        seen_password=1
        ;;
      *)
        printf '%s\n' "${line}"
        ;;
    esac
  done <"${template}" >"${temp_file}"
  if ((seen_user != 1 || seen_password != 1)); then
    fail "Die Vorlage credentials.example.env enthält nicht beide Zeilen GEOFOX_USER= und GEOFOX_PASSWORD=."
  fi
  if [[ "$(stored_value GEOFOX_USER "${temp_file}")" != "${user}" ||
    "$(stored_value GEOFOX_PASSWORD "${temp_file}")" != "${password}" ]]; then
    fail "Die geschriebenen Zugangsdaten lassen sich nicht unverändert zurücklesen."
  fi
  chmod 0600 "${temp_file}"
  mv -f -- "${temp_file}" "${target}"
  temp_file=""
}

force=0
case "${1:-}" in
  "") ;;
  --force)
    force=1
    ;;
  -h | --help)
    usage
    exit 0
    ;;
  *)
    usage >&2
    fail "Unbekannte Option: $1"
    ;;
esac
if (($# > 1)); then
  usage >&2
  fail "Zu viele Argumente."
fi

[[ -f "${template}" ]] || fail "Die Vorlage ${template} fehlt."

mkdir -p "${data_dir}"
chmod 0700 "${data_dir}" ||
  fail "Die Rechte von ${data_dir} lassen sich nicht setzen; gehört das Verzeichnis einem anderen Benutzer?"

if ((force == 0)) && credentials_complete; then
  chmod 0600 "${target}"
  echo "Geofox-Zugangsdaten sind bereits vollständig hinterlegt: ${target}"
  echo "Zum Ersetzen mit --force aufrufen."
  exit 0
fi

echo "Geofox-Zugangsdaten einrichten" >&2
echo "Das Passwort bleibt bei der Eingabe unsichtbar." >&2
prompt_nonempty geofox_user "Geofox Application-ID: " false
prompt_nonempty geofox_password "Geofox Passwort: " true

# The backend stores the user trimmed; do the same here.
geofox_user="${geofox_user#"${geofox_user%%[![:space:]]*}"}"
geofox_user="${geofox_user%"${geofox_user##*[![:space:]]}"}"
check_value "Die Application-ID" "${geofox_user}"
check_value "Das Passwort" "${geofox_password}"

write_credentials "${geofox_user}" "${geofox_password}"
unset geofox_password

echo "Geofox-Zugangsdaten wurden gespeichert: ${target} (nur für den Eigentümer lesbar)"
