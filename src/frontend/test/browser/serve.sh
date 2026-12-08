#!/usr/bin/env bash
set -euo pipefail

fixture=$(mktemp -d)
pid=
cleanup() {
  if [[ -n "$pid" ]]; then
    kill "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  fi
  rm -rf -- "$fixture"
}
trap cleanup EXIT
trap 'exit 0' INT TERM

mkdir "$fixture/config"
printf '%s\n' '{"server":{"refresh_models_on_start":false},"defaults":{"provider":"dummy","model":"dummy","agent":"default"}}' > "$fixture/config/config.json"
printf '%s\n' '{"providers":[{"id":"dummy","vendor":"dummy"}]}' > "$fixture/config/providers.json"
printf '%s\n' '{"update_auto_check":false}' > "$fixture/config/prefs.json"
go -C ../backend build -o "$fixture/microchat" .
"$fixture/microchat" -config "$fixture/config" -data "$fixture/data" \
  -addr 127.0.0.1:0 -web-addr "127.0.0.1:${MICROCHAT_BROWSER_TEST_PORT}" -web-dir "$PWD/dist" &
pid=$!
wait "$pid"
