package main

import (
	"context"
	"embed"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"music-orchestrator-be/internal/alert"
	"music-orchestrator-be/internal/api"
	"music-orchestrator-be/internal/auth"
	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/scheduler"
	"music-orchestrator-be/internal/store"
	"music-orchestrator-be/internal/ws"
)

//go:embed web/*
var webAssets embed.FS

func main() {
	cfg := config.Load()

	st, err := store.New(cfg)
	if err != nil {
		log.Fatalf("failed to initialize store: %v", err)
	}

	// Frequent updates are written once a second; save what is pending
	// when the server is stopped (Ctrl+C, systemd/docker stop).
	stopSig := make(chan os.Signal, 1)
	signal.Notify(stopSig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stopSig
		log.Println("Stopping: saving state")
		_ = st.Close()
		os.Exit(0)
	}()

	authMgr := auth.NewManager(st, cfg.SessionTTLHours)
	hub := ws.NewHub(st)
	engine := scheduler.NewEngine(st, hub)
	// Auto-pilot: start a device's worker when it connects (if enabled in
	// settings).
	hub.OnDeviceConnected = engine.AutoStartOnConnect
	// Network alerts: report phones that stay disconnected to the webhook
	// set on the dashboard (n8n → Zalo group).
	go alert.NewMonitor(st).Run(context.Background())
	h := api.NewHandler(st, authMgr, hub, engine)

	subFS, err := fs.Sub(webAssets, "web")
	if err != nil {
		log.Fatalf("failed to load embedded web UI: %v", err)
	}

	mux := http.NewServeMux()

	// Public Endpoints
	mux.HandleFunc("GET /api/v1/health", h.Health)
	mux.HandleFunc("POST /api/v1/auth/login", h.Login)

	// Device Client Endpoints (Protected by Device API Token)
	mux.HandleFunc("GET /ws", authMgr.RequireDeviceAPI(hub.ServeWS))
	mux.HandleFunc("POST /api/v1/device/register", authMgr.RequireDeviceAPI(h.RegisterDevice))
	mux.HandleFunc("POST /api/v1/device/telemetry", authMgr.RequireDeviceAPI(h.PostTelemetry))

	// Admin Protected APIs (Protected by Admin Session Cookie)
	mux.HandleFunc("POST /api/v1/auth/logout", authMgr.RequireAdminAPI(h.Logout))
	mux.HandleFunc("POST /api/v1/auth/change-password", authMgr.RequireAdminAPI(h.ChangePassword))
	mux.HandleFunc("POST /api/v1/auth/rotate-device-token", authMgr.RequireAdminAPI(h.RotateDeviceToken))

	mux.HandleFunc("GET /api/v1/admin/settings", authMgr.RequireAdminAPI(h.GetAdminProfileAndSettings))
	mux.HandleFunc("PUT /api/v1/admin/settings", authMgr.RequireAdminAPI(h.UpdateSettings))
	mux.HandleFunc("POST /api/v1/admin/alert/test", authMgr.RequireAdminAPI(h.TestAlert))

	mux.HandleFunc("GET /api/v1/admin/devices", authMgr.RequireAdminAPI(h.ListDevices))
	mux.HandleFunc("DELETE /api/v1/admin/devices/{id}", authMgr.RequireAdminAPI(h.DeleteDevice))
	mux.HandleFunc("POST /api/v1/admin/devices/{id}/command", authMgr.RequireAdminAPI(h.SendDeviceCommand))
	mux.HandleFunc("POST /api/v1/admin/devices/{id}/start", authMgr.RequireAdminAPI(h.StartWorker))
	mux.HandleFunc("POST /api/v1/admin/devices/{id}/stop", authMgr.RequireAdminAPI(h.StopWorker))
	mux.HandleFunc("POST /api/v1/admin/devices/batch-action", authMgr.RequireAdminAPI(h.BatchDeviceAction))

	mux.HandleFunc("GET /api/v1/admin/catalog", authMgr.RequireAdminAPI(h.GetCatalog))
	mux.HandleFunc("POST /api/v1/admin/catalog/import", authMgr.RequireAdminAPI(h.ImportCatalog))
	mux.HandleFunc("POST /api/v1/admin/catalog/sync-url", authMgr.RequireAdminAPI(h.SyncCatalogURL))
	mux.HandleFunc("DELETE /api/v1/admin/catalog/{id}", authMgr.RequireAdminAPI(h.DeleteCatalogItem))

	mux.HandleFunc("GET /api/v1/admin/telemetry", authMgr.RequireAdminAPI(h.ListTelemetry))
	mux.HandleFunc("GET /api/v1/admin/telemetry/export.csv", authMgr.RequireAdminAPI(h.ExportTelemetryCSV))

	// Admin UI Pages
	mux.HandleFunc("GET /admin/login", func(w http.ResponseWriter, r *http.Request) {
		if authMgr.IsAuthenticated(r) {
			http.Redirect(w, r, "/admin", http.StatusFound)
			return
		}
		data, _ := fs.ReadFile(subFS, "login.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(data)
	})

	mux.HandleFunc("GET /admin", authMgr.RequireAdminPage(func(w http.ResponseWriter, r *http.Request) {
		data, _ := fs.ReadFile(subFS, "index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(data)
	}))

	mux.HandleFunc("GET /admin/app.js", authMgr.RequireAdminPage(func(w http.ResponseWriter, r *http.Request) {
		data, _ := fs.ReadFile(subFS, "app.js")
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		_, _ = w.Write(data)
	}))

	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/admin", http.StatusFound)
	})

	log.Printf("Music Orchestrator Backend listening on %s (Admin UI: http://localhost%s/admin)", cfg.ServerAddr, cfg.ServerAddr)
	if err := http.ListenAndServe(cfg.ServerAddr, mux); err != nil {
		log.Fatal(err)
	}
}
