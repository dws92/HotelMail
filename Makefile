.PHONY: build test perf demo vuln
build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/hotelmail ./cmd/hotelmail
test:
	go test ./...
perf:
	HM_PERF=1 go test -run Perf -v ./internal/store
demo:
	go run ./cmd/hotelmail-demo
vuln:
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...
