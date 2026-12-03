FROM golang:1.22-alpine AS builder
WORKDIR /app
COPY music-orchestrator-be/go.mod ./
RUN go mod download
COPY music-orchestrator-be/ ./
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o /music-orchestrator-server ./cmd/server

FROM alpine:3.20
RUN apk --no-cache add ca-certificates tzdata
WORKDIR /opt/music-orchestrator
COPY --from=builder /music-orchestrator-server .
RUN mkdir -p /opt/music-orchestrator/data
EXPOSE 8090
CMD ["./music-orchestrator-server"]
