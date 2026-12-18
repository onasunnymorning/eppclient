#!/usr/bin/env bash
# Starts and stops the EPP mock servers used by the integration tests.
#
# The servers run from the riftcell/epp-mock Docker image
# (https://github.com/riftcell/epp-test). One container is the main stateful
# mock with the admin API; the others each run with one fault or option.
#
#   integration/mock.sh up     start the containers, wait until they accept
#                              connections, and print KEY=VALUE lines for the
#                              environment the tests read
#   integration/mock.sh down   remove the containers
#
# Settings (environment):
#   EPP_MOCK_IMAGE   image to run (default riftcell/epp-mock:v1.4.0)
#   DOCKER           container CLI (default docker; podman also works)
set -euo pipefail

IMAGE="${EPP_MOCK_IMAGE:-riftcell/epp-mock:v1.4.0}"
DOCKER="${DOCKER:-docker}"
PREFIX="eppclient-mock"
HOST="127.0.0.1"
ADMIN_TOKEN="eppclient-integration"

# name|host port|one extra KEY=VALUE for the container (optional)|flags
# The main mock: frozen clock at a fixed start and a 5 day transfer window,
# which only takes effect when a test advances the clock. The rgp mock is the
# same with the redemption grace period on (delete then keeps the domain).
# Both have the admin API, on host ports 8700 and 8701.
SERVERS=(
	"main|7700|EPP_MOCK_ADMIN_TOKEN=${ADMIN_TOKEN}|--clock-start 2026-01-01T00:00:00Z --transfer-window 120h --admin-addr 0.0.0.0:8700"
	"rgp|7702|EPP_MOCK_ADMIN_TOKEN=${ADMIN_TOKEN}|--clock-start 2026-01-01T00:00:00Z --transfer-window 120h --rgp --admin-addr 0.0.0.0:8700"
	"strict|7701|EPP_MOCK_AUTH_USERS=reg-a:right-password,reg-pw:old-password|--auth strict"
	"login-always|7710||--login-mode always"
	"login-flap|7711||--login-mode flap --login-fail-count 2"
	"login-hang|7712||--login-mode hang"
	"login-disconnect|7713||--login-mode disconnect"
	"disconnect-after-2|7714||--disconnect-after 2"
	"malformed-invalid-xml|7715||--malformed-frame invalid_xml"
	"malformed-garbage|7716||--malformed-frame garbage"
	"malformed-length-overflow|7717||--malformed-frame length_overflow"
	"mismatch-info|7718||--fault-mismatch domain:info"
	"slow|7719||--response-delay 1s"
)

# env var name for a server, e.g. login-flap -> EPP_MOCK_FAULT_LOGIN_FLAP.
var_name() {
	case "$1" in
	main) echo EPP_MOCK_ADDR ;;
	rgp) echo EPP_MOCK_RGP_ADDR ;;
	strict) echo EPP_MOCK_STRICT_ADDR ;;
	*) echo "EPP_MOCK_FAULT_$(echo "$1" | tr 'a-z-' 'A-Z_')" ;;
	esac
}

wait_for_port() {
	local port=$1
	for _ in $(seq 1 60); do
		if (echo >"/dev/tcp/${HOST}/${port}") 2>/dev/null; then
			return 0
		fi
		sleep 0.5
	done
	echo "mock.sh: nothing listening on ${HOST}:${port} after 30s" >&2
	return 1
}

down() {
	local ids
	ids=$("$DOCKER" ps -aq --filter "name=^${PREFIX}-") || true
	if [ -n "$ids" ]; then
		# shellcheck disable=SC2086 # word splitting of container ids is intended
		"$DOCKER" rm -f $ids >/dev/null
	fi
}

up() {
	down
	for spec in "${SERVERS[@]}"; do
		IFS='|' read -r name port envs flags <<<"$spec"
		local args=(run -d --name "${PREFIX}-${name}" -p "${HOST}:${port}:7700")
		case "$name" in
		main) args+=(-p "${HOST}:8700:8700") ;;
		rgp) args+=(-p "${HOST}:8701:8700") ;;
		esac
		if [ -n "$envs" ]; then
			args+=(-e "$envs")
		fi
		# shellcheck disable=SC2206 # flags are split into words on purpose
		args+=("$IMAGE" $flags)
		"$DOCKER" "${args[@]}" >/dev/null
	done
	for spec in "${SERVERS[@]}"; do
		IFS='|' read -r name port _ _ <<<"$spec"
		if ! wait_for_port "$port"; then
			"$DOCKER" logs "${PREFIX}-${name}" >&2 || true
			exit 1
		fi
		echo "$(var_name "$name")=${HOST}:${port}"
	done
	wait_for_port 8700
	wait_for_port 8701
	echo "EPP_MOCK_ADMIN_URL=http://${HOST}:8700"
	echo "EPP_MOCK_RGP_ADMIN_URL=http://${HOST}:8701"
	echo "EPP_MOCK_ADMIN_TOKEN=${ADMIN_TOKEN}"
}

case "${1:-}" in
up) up ;;
down) down ;;
*)
	echo "usage: $0 up|down" >&2
	exit 2
	;;
esac
