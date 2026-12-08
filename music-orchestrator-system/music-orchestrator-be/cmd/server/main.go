package main

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"music-orchestrator-be/internal/alert"
	"music-orchestrator-be/internal/api"
	"music-orchestrator-be/internal/auth"
	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/proxycheck"
	"music-orchestrator-be/internal/proxyrotate"
	"music-orchestrator-be/internal/scheduler"
	"music-orchestrator-be/internal/spotifylink"
	"music-orchestrator-be/internal/store"
	"music-orchestrator-be/internal/trackcount"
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

	// Random album order and auto start are no longer settings: always on,
	// also for a state.json saved with them off. Alerts used to go to an n8n
	// webhook (Zalo); they now need a Telegram bot, so alerts saved as on
	// without one are turned off until a bot is set.
	st.UpdateSettings(func(s *models.SystemSettings) {
		s.PinAlwaysOn()
		if !s.TelegramReady() {
			s.AlertEnabled = false
		}
	})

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
	// Spotify albums open with a link that plays them (first track read
	// from Spotify's public embed page).
	engine.SetSpotifyLinks(&spotifylink.Resolver{})
	// Auto-pilot: a phone that connects plays, unless it was turned Off.
	hub.OnDeviceConnected = engine.AutoStartOnConnect
	// Network alerts: a Telegram bot reports phones that stay disconnected.
	telegram := alert.Telegram{BaseURL: cfg.TelegramAPIURL}
	go alert.NewMonitor(st, telegram).Run(context.Background())
	// SOCKS5 proxy health monitor: checks assigned proxies every 60s. A
	// change goes to the log; the Telegram alert comes from the alert
	// monitor above (once per outage, with its phones).
	proxyMon := proxycheck.NewMonitor(st, "")
	go proxyMon.Run(context.Background(), func(proxyName, deviceLabel, status, message string) {
		log.Printf("[ProxyMonitor] %s %s: %s", status, proxyName, message)
		level := "OK"
		if status == "PROXY_DEAD" {
			level = "WARN"
		}
		st.AddTelemetry(models.TelemetryLog{
			ID:      fmt.Sprintf("proxymon_%d", time.Now().UnixNano()),
			Action:  status,
			Status:  level,
			Message: message,
		})
	})
	// Track totals of Apple Music albums, for track counts in percent:
	// looked up now for albums that lack one, and after each import or edit.
	tracks := trackcount.NewFiller(st, trackcount.Apple{})
	tracks.Kick()
	h := api.NewHandler(st, authMgr, hub, engine, tracks, telegram)
	// ProxyPanel proxies get a new IP before a phone opens an album again
	// from an IP it played it from, and from the dashboard's Đổi IP.
	rotator := proxyrotate.New(st)
	engine.SetIPRotator(rotator)
	h.SetRotator(rotator)
	// ProxyPanel can change a proxy's connection details: phones on it get
	// the new ones (read again after each rotation and every 5 minutes).
	// They are told of every new IP too (apps from 5.5 then free the old
	// IP's sessions).
	rotator.OnProxyChanged = h.PushProxyToUsers
	go rotator.RunCredentialWatch(context.Background())

	subFS, err := fs.Sub(webAssets, "web")
	if err != nil {
		log.Fatalf("failed to load embedded web UI: %v", err)
	}
	ui, err := loadAdminUI(subFS)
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
	mux.HandleFunc("GET /api/v1/device/proxy", authMgr.RequireDeviceAPI(h.DeviceProxy))

	// Admin Protected APIs (Protected by Admin Session Cookie)
	mux.HandleFunc("POST /api/v1/auth/logout", authMgr.RequireAdminAPI(h.Logout))
	mux.HandleFunc("POST /api/v1/auth/change-password", authMgr.RequireAdminAPI(h.ChangePassword))

	mux.HandleFunc("GET /api/v1/admin/settings", authMgr.RequireAdminAPI(h.GetAdminProfileAndSettings))
	mux.HandleFunc("PUT /api/v1/admin/settings", authMgr.RequireAdminAPI(h.UpdateSettings))
	mux.HandleFunc("POST /api/v1/admin/alert/test", authMgr.RequireAdminAPI(h.TestAlert))
	mux.HandleFunc("POST /api/v1/admin/alert/telegram-chats", authMgr.RequireAdminAPI(h.TelegramChats))

	mux.HandleFunc("GET /api/v1/admin/devices", authMgr.RequireAdminAPI(h.ListDevices))
	mux.HandleFunc("PUT /api/v1/admin/devices/{id}", authMgr.RequireAdminAPI(h.UpdateDevice))
	mux.HandleFunc("DELETE /api/v1/admin/devices/{id}", authMgr.RequireAdminAPI(h.DeleteDevice))
	mux.HandleFunc("POST /api/v1/admin/devices/{id}/command", authMgr.RequireAdminAPI(h.SendDeviceCommand))
	mux.HandleFunc("POST /api/v1/admin/devices/{id}/identify", authMgr.RequireAdminAPI(h.IdentifyDevice))
	mux.HandleFunc("POST /api/v1/admin/devices/{id}/platforms/{platform}/retry", authMgr.RequireAdminAPI(h.RetryPlatform))
	mux.HandleFunc("POST /api/v1/admin/devices/{id}/start", authMgr.RequireAdminAPI(h.StartWorker))
	mux.HandleFunc("POST /api/v1/admin/devices/{id}/stop", authMgr.RequireAdminAPI(h.StopWorker))
	mux.HandleFunc("POST /api/v1/admin/devices/batch-action", authMgr.RequireAdminAPI(h.BatchDeviceAction))

	mux.HandleFunc("GET /api/v1/admin/catalog", authMgr.RequireAdminAPI(h.GetCatalog))
	mux.HandleFunc("POST /api/v1/admin/catalog/import", authMgr.RequireAdminAPI(h.ImportCatalog))
	mux.HandleFunc("PUT /api/v1/admin/catalog/{id}", authMgr.RequireAdminAPI(h.UpdateCatalogItem))
	mux.HandleFunc("DELETE /api/v1/admin/catalog/{id}", authMgr.RequireAdminAPI(h.DeleteCatalogItem))

	mux.HandleFunc("GET /api/v1/admin/groups", authMgr.RequireAdminAPI(h.ListGroups))
	mux.HandleFunc("POST /api/v1/admin/groups", authMgr.RequireAdminAPI(h.CreateGroup))
	mux.HandleFunc("PUT /api/v1/admin/groups/{id}", authMgr.RequireAdminAPI(h.UpdateGroup))
	mux.HandleFunc("DELETE /api/v1/admin/groups/{id}", authMgr.RequireAdminAPI(h.DeleteGroup))
	mux.HandleFunc("PUT /api/v1/admin/groups/{id}/rules", authMgr.RequireAdminAPI(h.SetGroupRules))
	mux.HandleFunc("GET /api/v1/admin/allocation", authMgr.RequireAdminAPI(h.GetAllocation))
	mux.HandleFunc("GET /api/v1/admin/stats", authMgr.RequireAdminAPI(h.GetStats))

	mux.HandleFunc("GET /api/v1/admin/telemetry", authMgr.RequireAdminAPI(h.ListTelemetry))
	mux.HandleFunc("GET /api/v1/admin/telemetry/export.csv", authMgr.RequireAdminAPI(h.ExportTelemetryCSV))

	mux.HandleFunc("GET /api/v1/admin/proxies", authMgr.RequireAdminAPI(h.ListProxies))
	mux.HandleFunc("POST /api/v1/admin/proxies", authMgr.RequireAdminAPI(h.ImportProxies))
	mux.HandleFunc("POST /api/v1/admin/proxies/{id}/check", authMgr.RequireAdminAPI(h.CheckProxy))
	mux.HandleFunc("POST /api/v1/admin/proxies/check-all", authMgr.RequireAdminAPI(h.CheckAllProxies))
	mux.HandleFunc("DELETE /api/v1/admin/proxies/{id}", authMgr.RequireAdminAPI(h.DeleteProxy))
	mux.HandleFunc("PUT /api/v1/admin/proxies/{id}/devices", authMgr.RequireAdminAPI(h.SetProxyDevices))
	mux.HandleFunc("POST /api/v1/admin/proxies/{id}/rotate", authMgr.RequireAdminAPI(h.RotateProxy))
	mux.HandleFunc("POST /api/v1/admin/proxypanel/import", authMgr.RequireAdminAPI(h.ImportProxyPanel))
	mux.HandleFunc("PUT /api/v1/admin/proxypanel/keys/{id}", authMgr.RequireAdminAPI(h.UpdateProxyPanelKey))
	mux.HandleFunc("DELETE /api/v1/admin/proxypanel/keys/{id}", authMgr.RequireAdminAPI(h.DeleteProxyPanelKey))
	mux.HandleFunc("PUT /api/v1/admin/devices/{id}/proxy", authMgr.RequireAdminAPI(h.AssignDeviceProxy))

	// Admin UI Pages
	mux.HandleFunc("GET /admin/login", func(w http.ResponseWriter, r *http.Request) {
		if authMgr.IsAuthenticated(r) {
			http.Redirect(w, r, "/admin", http.StatusFound)
			return
		}
		writeUIFile(w, "text/html; charset=utf-8", ui.login)
	})

	mux.HandleFunc("GET /admin", authMgr.RequireAdminPage(func(w http.ResponseWriter, r *http.Request) {
		writeUIFile(w, "text/html; charset=utf-8", ui.index)
	}))

	mux.HandleFunc("GET /admin/app.js", authMgr.RequireAdminPage(func(w http.ResponseWriter, r *http.Request) {
		writeUIFile(w, "application/javascript; charset=utf-8", ui.appJS)
	}))

	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/admin", http.StatusFound)
	})

	log.Printf("Music Orchestrator Backend listening on %s (Admin UI: http://localhost%s/admin)", cfg.ServerAddr, cfg.ServerAddr)
	if err := http.ListenAndServe(cfg.ServerAddr, mux); err != nil {
		log.Fatal(err)
	}
}
