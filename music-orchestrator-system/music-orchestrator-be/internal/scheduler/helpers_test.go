package scheduler

import (
	"net/http"

	"music-orchestrator-be/internal/ws"
)

func httpHandler(hub *ws.Hub) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", hub.ServeWS)
	return mux
}
