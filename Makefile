.PHONY: test test-integration build
test:
	go test -v ./...

# Opt-in integration tests against the riftcell/epp-mock Docker image.
# Needs docker (or DOCKER=podman). The containers are removed afterwards.
test-integration:
	@trap 'integration/mock.sh down' EXIT; \
	env=$$(integration/mock.sh up) || exit 1; \
	set -a; eval "$$env"; set +a; \
	go test -v -race -count=1 -tags integration ./integration/

build:
	go build -o epp ./cmd/epp
