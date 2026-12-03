.PHONY: tidy test run build-linux

tidy:
	cd music-orchestrator-be && go mod tidy

test:
	cd music-orchestrator-be && go test -v ./...

run:
	cd music-orchestrator-be && go run ./cmd/server

build-linux:
	cd music-orchestrator-be && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o ../dist/music-orchestrator-server ./cmd/server
