#!/usr/bin/env bash
# Runs on the single authorized app host. No network or deployment on "request".
set -euo pipefail
umask 077
die() {
    echo "$*" >&2; exit 1
}
[[ $# == 7 ]] || die 'request|execute stage|switch|worker|migrate blue|green|- VERSION SHA MANIFEST RUN_ID'
mode=$1 action=$2 SLOT=$3 version=$4 sha=$5 manifest=$6 run=$7
[[ $mode == request || $mode == execute ]] || die "Unknown mode"
[[ $version =~ ^v[0-9][0-9A-Za-z.-]*$ && $sha =~ ^[0-9a-f]{40}$ && $run =~ ^[1-9][0-9]*$ ]] || die "Invalid release arguments"
case "$action:$SLOT" in
    stage:blue | stage:green | switch:blue | switch:green | worker:- | migrate:-) ;;
    *) die "Unknown action or slot" ;;
esac
manifest=$(realpath -e -- "$manifest")
cd "$(dirname "$0")/../.."
prod=deploy/production
state=/var/lib/atlas
snapshot=$(mktemp -d "$state/manifest.XXXXXXXX")
trap 'rm -f "$snapshot/release.json"; rmdir "$snapshot"' EXIT
cat "$manifest" >"$snapshot/release.json"
manifest="$snapshot/release.json"
route=$state/routes/active.yaml
exec 9>"$state/operations.lock"
flock -n 9 || die "Deployment in progress"
previous=none
if [[ -e $route ]]; then
    read -r marker active activeSHA <"$route"
    [[ $marker == '#' && $active =~ ^(blue|green)$ && $activeSHA =~ ^[0-9a-f]{40}$ ]] || die "Unknown active route"
    [[ $active != "$SLOT" ]] || die "Target is active"
    previous=$active:$activeSHA
fi
digest=$(sha256sum <"$manifest")
request="atlas-production $action $SLOT $version $sha ${digest%% *} $run $previous"
if [[ $mode == request ]]; then
    echo "$request"
    exit 0
fi

repo=MasTec-Geomatics/project-atlas-go
record="$state/history/$run-$action"
signature="$state/approvals/$run-$action.sig"
ssh-keygen -Y verify -f /etc/atlas/deploy-owners -I atlas-owner -n atlas-deployment -s "$signature" <<<"$request"
gh api "repos/$repo/actions/runs/$run" | jq -e --arg title "Authorize $version at $sha" '
    .path == ".github/workflows/deploy.yml" and .head_branch == "main" and
    .event == "workflow_dispatch" and .display_title == $title and .conclusion == "success"
' >/dev/null || die "Production approval run failed or mismatched"

images=$(scripts/release/verify-release.sh "$version" "$sha" "$manifest")
unset API_IMAGE WEB_IMAGE WORKER_IMAGE MIGRATE_IMAGE
while IFS='=' read -r name image; do
    [[ $name =~ ^(API|WEB|WORKER|MIGRATE)_IMAGE$ && $image =~ ^ghcr.io/[a-z0-9./_-]+@sha256:[0-9a-f]{64}$ ]] || die "Unexpected verifier output"
    export "$name=$image"
done <<<"$images"
: "${API_IMAGE:?}" "${WEB_IMAGE:?}" "${WORKER_IMAGE:?}" "${MIGRATE_IMAGE:?}"
export SLOT
[[ ${ATLAS_DB_HOST:?} =~ ^[a-zA-Z0-9][a-zA-Z0-9.-]*$ ]] || die "Invalid database DNS name"
compose=(docker compose --env-file /dev/null)
slot=("${compose[@]}" -p "atlas-$SLOT" -f "$prod/slot.yaml")

read_db() {
    PGSSLMODE=verify-full PGSSLROOTCERT=/etc/atlas/postgres-ca.crt \
        PGUSER="${ATLAS_CHECK_USER:?}" PGPASSWORD="${ATLAS_CHECK_PASSWORD:?}" \
        psql -X -w -h "$ATLAS_DB_HOST" -p 5432 -d "$1" -At -v ON_ERROR_STOP=1 \
        -c "$2"
}

check_schema() {
    local db applied migrations file id
    for db in atlas reference; do
        migrations=$(git ls-tree --name-only "$sha:api/internal/migrations/$db")
        [[ -n $migrations ]] || die "Missing migrations"
        applied=$(read_db "$db" 'SELECT version_id FROM (SELECT DISTINCT ON (version_id) version_id, is_applied FROM public.atlas_goose_version ORDER BY version_id, id DESC) latest WHERE is_applied')
        while read -r file; do
            [[ $file =~ ^([0-9]+)_.+\.sql$ ]] || continue
            id=$((10#${BASH_REMATCH[1]}))
            grep -qxF "$id" <<<"$applied" || die "Missing $db migration $id"
        done <<<"$migrations"
    done
    # River applies its own migration line after Goose (riverpgxv5 v0.51.2).
    [[ $(read_db reference "SELECT count(DISTINCT version) = 8 FROM atlas_jobs.river_migration WHERE line='main' AND version BETWEEN 1 AND 8") == t ]] || die "Incomplete River migration history"
}

health() { jq -e --arg version "$version" '.status=="OK" and .version==$version' >/dev/null; }
retain_assets() (
    # Both slots must serve lazy chunks referenced by existing browser sessions.
    local source file target
    source=$(docker create --network none "$WEB_IMAGE")
    trap 'docker rm "$source" >/dev/null' EXIT
    docker cp "$source:/usr/share/nginx/html/assets" "$record/assets"
    for file in "$record/assets/"*; do
        [[ -f $file && ! -L $file ]] || die "Expected flat, hashed web assets"
        target="$state/assets/${file##*/}"
        if [[ -e $target ]]; then
            cmp -s "$file" "$target" || die "Asset name collision"
        else
            install -m 0644 "$file" "$target"
        fi
    done
)

smoke() {
    local service id expected
    for service in api web; do
        id=$("${slot[@]}" ps -q "$service")
        expected="${service^^}_IMAGE"
        [[ -n $id && $(docker inspect -f '{{.Config.Image}} {{.State.Health.Status}}' "$id") == "${!expected} healthy" ]] || die "Unexpected $service image or health"
    done
    "${slot[@]}" exec -T api wget -qO- http://127.0.0.1:8000/api/health | health
    index=$("${slot[@]}" exec -T web wget -qO- http://127.0.0.1:8080/)
    [[ $index == *'id="root"'* ]] || die "Missing application root"
    [[ $index =~ src=\"(/assets/[a-zA-Z0-9._-]+\.js)\" ]] || die "Missing script"
    "${slot[@]}" exec -T web wget -qO /dev/null "http://127.0.0.1:8080${BASH_REMATCH[1]}"
}

# One signed authorization per operation per run, including failed attempts.
mkdir "$record"
cp "$signature" "$record/approval.sig"
echo "$request" >"$record/request"
echo "$images" >"$record/images"
date -u >"$record/started"
if [[ $action == migrate || $action == worker ]]; then
    running=$(docker ps -q --filter 'name=^/atlas-production-worker$')
    [[ -z $running ]] || die "Drain and stop the existing worker first"
fi
if [[ $action == migrate ]]; then
    for target in atlas reference; do
        "${compose[@]}" -f "$prod/migrate.yaml" run --pull always --rm -T migrate "$target"
    done
fi
check_schema
case "$action" in
    worker)
        drained=$(read_db reference "SELECT NOT EXISTS (SELECT FROM atlas_etl.executions WHERE finished_at IS NULL)
            AND NOT EXISTS (SELECT FROM atlas_jobs.river_job WHERE state NOT IN ('completed', 'cancelled', 'discarded'))")
        [[ $drained == t ]] || die "Nonterminal work remains. Resume only the originating compatible worker."
        "${compose[@]}" -f "$prod/worker.yaml" up --no-build --pull always --wait
        for attempt in {1..30}; do
            since=$(docker inspect -f '{{.State.StartedAt}}' atlas-production-worker)
            if docker logs --since "$since" atlas-production-worker 2>&1 | jq -Re -s --arg version "$version" 'split("\n") | any(.[] | fromjson?; .msg=="worker_started" and .version==$version)' &&
                [[ $(docker inspect -f '{{.State.Running}}' atlas-production-worker) == true ]]; then
                break
            fi
            [[ $attempt != 30 ]] || die "Worker startup was not confirmed"
            sleep 2
        done
        ;;
    stage)
        retain_assets
        "${slot[@]}" up --no-build --pull always --wait --wait-timeout 120
        smoke
        ;;
    switch)
        smoke
        # Rename within one filesystem so both Traefik targets change together.
        new=$(mktemp "$state/route.XXXXXX")
        {
            echo "# $SLOT $sha"
            sed -e "s|http://api:|http://api-$SLOT:|" -e "s|http://web:|http://web-$SLOT:|" deploy/local/traefik.yaml
        } >"$new"
        mv -T "$new" "$route"
        for attempt in {1..15}; do
            if curl -fsS --max-time 4 http://127.0.0.1:18000/api/health | health &&
                curl -fsS --max-time 4 http://127.0.0.1:18000/api/ready >/dev/null &&
                [[ $(curl -fsS --max-time 4 http://127.0.0.1:18000/) == "$index" ]]; then
                break
            fi
            [[ $attempt != 15 ]] || die "Traffic may have switched. Inspect routing and seek rollback approval."
            sleep 2
        done
        ;;
esac
date -u >"$record/completed"
