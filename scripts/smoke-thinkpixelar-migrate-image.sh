#!/bin/sh
set -eu

docker_bin=${DOCKER:-docker}
image=${MIGRATE_IMAGE:-thinkpixelar-migrate:development}

user=$("$docker_bin" image inspect --format '{{.Config.User}}' "$image")
if [ "$user" != "65532:65532" ]; then
	echo "migrate image smoke: expected user 65532:65532, got $user" >&2
	exit 1
fi

entrypoint=$("$docker_bin" image inspect --format '{{join .Config.Entrypoint " "}}' "$image")
if [ "$entrypoint" != "/usr/local/bin/migrate" ]; then
	echo "migrate image smoke: unexpected entrypoint $entrypoint" >&2
	exit 1
fi

usage=$("$docker_bin" run --rm --network none \
	--read-only --cap-drop ALL --security-opt no-new-privileges \
	"$image")
printf '%s\n' "$usage" | grep -Fq 'API replicas never migrate automatically' || {
	echo "migrate image smoke: unexpected usage output" >&2
	exit 1
}

result=0
"$docker_bin" run --rm --network none \
	--read-only --cap-drop ALL --security-opt no-new-privileges \
	"$image" up >/dev/null 2>&1 || result=$?
if [ "$result" != 2 ]; then
	echo "migrate image smoke: expected exit code 2 without database URL, got $result" >&2
	exit 1
fi

echo "migrate image smoke: non-root, read-only usage and fail-closed validation passed"
