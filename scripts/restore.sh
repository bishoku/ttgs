#!/bin/sh
# Restore only to a fresh, explicitly named Compose project and empty volumes.
set -eu
src=${1:?usage: restore.sh backup-directory new-compose-project}
project=${2:?fresh compose project required}
(cd "$src" && shasum -a 256 -c SHA256SUMS)
if [ -n "$(docker volume ls -q --filter "label=com.docker.compose.project=$project")" ]; then
 echo "Target project already has volumes" >&2; exit 1
fi
docker compose -p "$project" up --wait -d postgres
docker compose -p "$project" exec -T postgres pg_restore -U ttgs -d ttgs --exit-on-error < "$src/metadata.dump"
docker compose -p "$project" run --no-deps --rm -T --entrypoint tar app -C /data -xzf - < "$src/snapshots.tar.gz"
docker compose -p "$project" up -d --wait
