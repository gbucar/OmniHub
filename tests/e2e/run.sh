#!/usr/bin/env bash
set -euo pipefail

repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
case ${E2E_ENGINE:-docker} in
  docker) engine=docker; export E2E_RUNNER_USER="$(id -u):$(id -g)" ;;
  podman) engine=podman; export E2E_RUNNER_USER=0:0 ;; # Root in rootless Podman maps to the caller.
  *) echo 'E2E_ENGINE must be docker or podman' >&2; exit 2 ;;
esac
"$engine" compose version

artifacts=
if [[ -n ${E2E_ARTIFACTS_DIR:-} ]]; then
  mkdir -p -- "$E2E_ARTIFACTS_DIR"
  artifacts=$(cd -- "$E2E_ARTIFACTS_DIR" && pwd)
fi

stage=$(mktemp -d "${TMPDIR:-/tmp}/omnihub-e2e-XXXXXXXX")
project="omnihub-e2e-${stage##*-}"
project=${project,,}
compose=("$engine" compose --env-file /dev/null -p "$project" -f "$stage/docker-compose.test.yml")
started=false
cleanup() {
  status=$?
  if $started; then
    if (( status != 0 )); then
      "${compose[@]}" logs --tail 100 db postgrest admin-dashboard >&2 || true
    fi
    "${compose[@]}" down -v --remove-orphans --rmi local || status=1
  fi
  if [[ -n $artifacts ]]; then
    for report in playwright-report test-results; do
      if [[ -d $stage/tests/$report ]]; then
        cp -R -- "$stage/tests/$report" "$artifacts/" || status=1
      fi
    done
  fi
  rm -rf -- "$stage" || status=1
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

cp -- "$repo/docker-compose.test.yml" "$stage/"
mkdir -- "$stage/initdb" "$stage/dashboard" "$stage/tests"
# Keep the normal schema/password migrations, not the 98/99 deployment
# inventory, vendor credentials or deployment bootstrap hooks.
for path in "$repo"/src/db/migrations/*; do
  case ${path##*/} in
    98*|99*) continue ;;
    *.sql|*.sh) cp -p -- "$path" "$stage/initdb/" ;;
  esac
done
cp -- "$repo/tests/e2e/seed.sql" "$stage/initdb/98_seed_test_data.sql"

# Only build/mount staged inputs. In particular do not copy .env, .npmrc,
# local dependencies or generated output into the test containers.
tar -C "$repo/src/admin-dashboard" --exclude='.env*' --exclude='.npmrc' \
  -cf - Dockerfile.dev package.json package-lock.json svelte.config.js tsconfig.json vite.config.ts src static |
  tar -C "$stage/dashboard" -xf -
tar -C "$repo/tests/e2e" -cf - package.json package-lock.json playwright.config.ts run-playwright.sh fixtures helpers specs |
  tar -C "$stage/tests" -xf -

started=true
"${compose[@]}" up --build -d db postgrest admin-dashboard
"${compose[@]}" run --rm --no-deps -T playwright-tests "$@"
