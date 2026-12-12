.PHONY: build test perf demo vuln release notices
# Eigene Builds heißen "dev" und aktualisieren sich nicht selbst; Releases baut GitHub (scripts/release.sh).
VERSION ?= dev
build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X hotelmail/internal/version.Version=$(VERSION)" -o bin/hotelmail ./cmd/hotelmail
test:
	go test ./...
perf:
	HM_PERF=1 go test -run Perf -v ./internal/store
demo:
	go run ./cmd/hotelmail-demo
vuln:
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...
release:
	scripts/release.sh $(VERSION)

notices:
	go run ./scripts/notices
