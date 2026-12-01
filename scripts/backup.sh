#!/bin/sh
# Start with an empty destination. Pause the single writer during the capture.
set -eu
dest=${1:?usage: backup.sh new-backup-directory}
umask 077
mkdir "$dest"
docker compose stop app
trap 'docker compose start app >/dev/null' EXIT
docker compose exec -T postgres pg_dump -U ttgs -d ttgs -Fc > "$dest/metadata.dump"
docker compose run --no-deps --rm -T --entrypoint tar app -C /data -czf - . > "$dest/snapshots.tar.gz"
(cd "$dest" && shasum -a 256 metadata.dump snapshots.tar.gz > SHA256SUMS)
