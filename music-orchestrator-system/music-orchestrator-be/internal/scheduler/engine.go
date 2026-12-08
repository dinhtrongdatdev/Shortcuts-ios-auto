package scheduler

import (
	"context"
	"fmt"
	"log"
	"math/rand"
	"strings"
	"sync"
	"time"

	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
	"music-orchestrator-be/internal/ws"
)

// Timings in "seconds" (scaled by Engine.unit).
const (
	launchSettleSec   = 7   // wait after open_url before the first track counts
	switchPauseSec    = 2   // after pausing the old platform, before opening the new one
	afterPlaySec      = 2   // after pressing Play on a freshly opened album
	reopenAfterSec    = 25  // music paused on its own this long mid-album: open the album again
	reopenCheckSec    = 5   // how often a listen looks at the playback state
	startCheckSec     = 12  // a Spotify play link still paused this long after it was sent: send it again
	maxReopens        = 2   // reopens per album before moving to the next one
	silentRetryMaxSec = 300 // longest wait between albums that would not play
	afterNextSec      = 2   // gap after a "next" before the next track counts
	failureBackoffSec = 5   // wait before retrying after a failed album start
	offlineGraceSec   = 60  // how long a worker survives a WebSocket drop
	stallCheckSec     = 3   // how often to re-check a stalled Shortcuts loop
	minAckTimeoutSec  = 30
	minStaleAfterSec  = 45
)

type worker struct {
	id     uint64
	cancel context.CancelFunc
}

// SpotifyLinks looks up the link that makes the Spotify app play an album
// or playlist (package spotifylink, docs/SPOTIFY.md). It returns "" and no
// error for links it has nothing for.
type SpotifyLinks interface {
	Link(ctx context.Context, rawURL string) (string, error)
}

// IPRotator gives a proxy a new IP and returns it, "" when not known yet
// (package proxyrotate).
type IPRotator interface {
	Rotate(ctx context.Context, proxyID, reason, deviceID string) (string, error)
}

type Engine struct {
	mu      sync.Mutex
	workers map[string]worker
	nextID  uint64
	store   *store.Store
	hub     *ws.Hub
	// spotify is nil until SetSpotifyLinks: Spotify albums then open as
	// they are and get Play.
	spotify SpotifyLinks
	// rotator is nil until SetIPRotator: phones then open albums again
	// from the IP they played them from (see freshIP).
	rotator IPRotator
	// checkProxy checks a phone's proxy when its music stopped on its own
	// (proxyBroken). Tests replace it.
	checkProxy ProxyChecker
	// unit is the real length of one rule "second". Tests shrink it.
	unit time.Duration
}

func NewEngine(st *store.Store, hub *ws.Hub) *Engine {
	e := &Engine{
		workers:    make(map[string]worker),
		store:      st,
		hub:        hub,
		checkProxy: defaultProxyChecker,
		unit:       time.Second,
	}
	return e
}

// SetSpotifyLinks makes Spotify albums open with a link that plays them.
// Call it before any worker starts.
func (e *Engine) SetSpotifyLinks(l SpotifyLinks) {
	e.spotify = l
}

// SetIPRotator lets the engine give a phone's proxy a new IP before the
// phone opens an album again from an IP it played it from. Call it before
// any worker starts.
func (e *Engine) SetIPRotator(r IPRotator) {
	e.rotator = r
}

func (e *Engine) secs(n float64) time.Duration {
	return time.Duration(n * float64(e.unit))
}

// StartDeviceWorker starts (or restarts) playback on an online phone and
// turns it On. With an empty album list the worker waits for albums.
func (e *Engine) StartDeviceWorker(deviceID string) error {
	if !e.hub.IsOnline(deviceID) {
		return fmt.Errorf("thiết bị %s đang offline", deviceID)
	}

	// A restart: the new album's open_url replaces whatever the phone still
	// had queued, so the old worker ends without a stop to the phone and the
	// music is left playing.
	e.cancelWorker(deviceID)

	ctx, cancel := context.WithCancel(context.Background())
	e.mu.Lock()
	e.nextID++
	w := worker{id: e.nextID, cancel: cancel}
	e.workers[deviceID] = w
	e.mu.Unlock()

	// With random order (always in the server), the album the phone was on
	// before says nothing about the slot the new worker picks
	// (RandomizeStartAlbum): it must not count for that slot while other
	// phones choose theirs.
	random := e.store.GetSettings().RandomAlbumOrder
	e.store.UpdateDeviceProgress(deviceID, func(d *models.Device) {
		if random {
			d.CurrentAlbumIdx = -1
		}
		d.WorkerRunning = true
		d.CurrentState = "Starting"
		d.ConsecutiveFails = 0
		d.Enabled = true
		d.StoppedByUser = false
		d.StopUndelivered = false
	})

	go e.runLoop(ctx, deviceID, w.id)
	return nil
}

func (e *Engine) workerRunning(deviceID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	_, ok := e.workers[deviceID]
	return ok
}

// Enable result: what turning a phone On did.
type EnableResult int

const (
	EnabledStarted EnableResult = iota // the phone started playing
	EnabledRunning                     // it was already playing: left as it is
	EnabledOffline                     // it starts when it connects
)

// EnableDevice is the dashboard's On switch. The phone plays from now on
// and keeps at it until it is turned Off: the worker retries until music
// plays, and a phone that drops, reconnects or meets a server restart
// starts again by itself. A phone already playing is left alone, and an
// offline phone starts when it connects.
func (e *Engine) EnableDevice(deviceID string) (EnableResult, error) {
	if _, ok := e.store.GetDevice(deviceID); !ok {
		return 0, fmt.Errorf("không tìm thấy thiết bị %s", deviceID)
	}
	if e.workerRunning(deviceID) {
		e.store.UpdateDeviceProgress(deviceID, func(d *models.Device) {
			d.Enabled = true
			d.StoppedByUser = false
		})
		return EnabledRunning, nil
	}
	if !e.hub.IsOnline(deviceID) {
		e.store.UpdateDeviceProgress(deviceID, func(d *models.Device) {
			d.Enabled = true
			d.StoppedByUser = false
			d.StopUndelivered = false
		})
		return EnabledOffline, nil
	}
	if err := e.StartDeviceWorker(deviceID); err != nil {
		return 0, err
	}
	return EnabledStarted, nil
}

// EnableOne is the On switch of one phone, logged.
func (e *Engine) EnableOne(deviceID string) (EnableResult, error) {
	res, err := e.EnableDevice(deviceID)
	if err != nil {
		return res, err
	}
	switch res {
	case EnabledStarted:
		e.logEvent(deviceID, "", "", "ENABLED", "OK", "Đã bật: bắt đầu phát nhạc. Máy tự thử lại cho tới khi phát được nhạc.")
	case EnabledOffline:
		e.logEvent(deviceID, "", "", "ENABLED", "OK", "Đã bật, nhưng iPhone đang offline: máy sẽ tự phát khi kết nối.")
	}
	return res, nil
}

// EnableAll turns every known phone On, logged as one line. Phones already
// playing keep their album. It returns how many started now and how many
// will start when they connect.
func (e *Engine) EnableAll() (started, waiting, running int) {
	for _, d := range e.store.ListDevices() {
		res, err := e.EnableDevice(d.ID)
		if err != nil {
			continue
		}
		switch res {
		case EnabledStarted:
			started++
		case EnabledOffline:
			waiting++
		case EnabledRunning:
			running++
		}
	}
	if started+waiting+running > 0 {
		msg := fmt.Sprintf("Bật phát hàng loạt: %d máy bắt đầu phát", started)
		if running > 0 {
			msg += fmt.Sprintf(", %d máy đang phát giữ nguyên", running)
		}
		if waiting > 0 {
			msg += fmt.Sprintf(", %d máy offline sẽ tự phát khi kết nối", waiting)
		}
		e.logEvent("", "", "", "ENABLE_ALL", "OK", msg+".")
	}
	return started, waiting, running
}

// cancelWorker ends the device's worker, if it has one, without telling the
// phone anything.
func (e *Engine) cancelWorker(deviceID string) {
	e.mu.Lock()
	w, ok := e.workers[deviceID]
	if ok {
		delete(e.workers, deviceID)
	}
	e.mu.Unlock()
	if ok {
		w.cancel()
	}
}

// sendStop tells the phone to stop: "stop" clears the commands still queued
// on it (app v4.3+ also pauses Apple Music the moment it arrives), and an
// app that reports its playback state (v4.2+) also gets "pause", which it
// only acts on while music is playing. Older apps can only toggle, which
// could start paused music, so they get no pause. It reports whether the
// phone got the stop.
func (e *Engine) sendStop(deviceID string) bool {
	pollSec := e.store.GetSettings().DefaultPollSec
	now := time.Now().UnixMilli()
	if e.hub.SendCommand(deviceID, models.CommandPayload{
		TaskID:      fmt.Sprintf("stop_%d", now),
		Action:      models.ActionStop,
		NextPollSec: pollSec,
	}) != nil {
		return false
	}
	if dev, ok := e.store.GetDevice(deviceID); ok && dev.SupportsPlayback {
		_ = e.hub.SendCommand(deviceID, models.CommandPayload{
			TaskID:      fmt.Sprintf("stop_pause_%d", now),
			Action:      models.ActionPause,
			NextPollSec: pollSec,
		})
	}
	return true
}

// stopDevice is the dashboard's Stop for one phone: end its worker, tell the
// phone to stop the music now, and keep it stopped, across reconnects and
// auto-start, until Start is pressed. It reports whether the phone got the
// stop; an offline phone gets it when it reconnects. It sends the stop
// whether or not a worker was running, since the music may still be playing
// after a server restart or a worker that ended on its own.
func (e *Engine) stopDevice(deviceID string) (delivered bool) {
	e.cancelWorker(deviceID)
	delivered = e.sendStop(deviceID)
	e.store.UpdateDeviceProgress(deviceID, func(d *models.Device) {
		d.WorkerRunning = false
		d.CurrentState = "Stopped"
		d.Enabled = false
		d.StoppedByUser = true
		d.StopUndelivered = !delivered
	})
	return delivered
}

// StopDeviceWorker is the Off switch of one phone (also used when a device
// is deleted).
func (e *Engine) StopDeviceWorker(deviceID string) {
	if e.stopDevice(deviceID) {
		e.logEvent(deviceID, "", "", "STOPPED", "OK", "Đã tắt: lệnh dừng nhạc đã gửi tới iPhone. Máy giữ trạng thái tắt cho tới khi bật lại.")
	} else {
		e.logEvent(deviceID, "", "", "STOPPED", "WARN", "Đã tắt, nhưng iPhone đang offline: lệnh dừng nhạc sẽ gửi khi máy kết nối lại.")
	}
}

// AutoStartOnConnect runs when a device connects. A phone turned Off stays
// off (and gets a stop it missed while offline). A phone turned On starts
// again. A phone never switched either way starts when AutoStartDevices is
// on and there is something to play. A device that comes back after a short
// drop keeps its running worker instead of restarting.
func (e *Engine) AutoStartOnConnect(deviceID string) {
	dev, ok := e.store.GetDevice(deviceID)
	if ok && dev.StoppedByUser {
		if dev.StopUndelivered && e.sendStop(deviceID) {
			e.store.UpdateDeviceProgress(deviceID, func(d *models.Device) {
				d.StopUndelivered = false
			})
			e.logEvent(deviceID, "", "", "STOP_DELIVERED", "OK", "iPhone đã kết nối lại và nhận lệnh dừng nhạc.")
		}
		return
	}
	if e.workerRunning(deviceID) {
		return
	}
	if ok && dev.Enabled {
		if err := e.StartDeviceWorker(deviceID); err != nil {
			e.logEvent(deviceID, "", "", "AUTO_START_FAILED", "WARN", fmt.Sprintf("Không tự phát lại được: %v", err))
			return
		}
		e.logEvent(deviceID, "", "", "RESUMED_ON_CONNECT", "OK", "Máy đang bật: iPhone kết nối nên tự phát nhạc lại.")
		return
	}
	if !e.store.GetSettings().AutoStartDevices || len(e.store.EnabledCatalog()) == 0 {
		return
	}
	if err := e.StartDeviceWorker(deviceID); err != nil {
		e.logEvent(deviceID, "", "", "AUTO_START_FAILED", "WARN", fmt.Sprintf("Không tự khởi chạy được: %v", err))
		return
	}
	e.logEvent(deviceID, "", "", "AUTO_STARTED", "OK", "Tự khởi chạy Auto khi thiết bị kết nối")
}

func (e *Engine) StartAllOnline() int {
	started := 0
	for _, id := range e.hub.OnlineDeviceIDs() {
		if err := e.StartDeviceWorker(id); err == nil {
			started++
		}
	}
	return started
}

// StopAll is Off for every known phone, logged as one line. It returns how
// many phones were stopped and how many of them were offline (they get the
// stop when they reconnect).
func (e *Engine) StopAll() (stopped, offline int) {
	for _, d := range e.store.ListDevices() {
		stopped++
		if !e.stopDevice(d.ID) {
			offline++
		}
	}
	if stopped > 0 {
		msg := fmt.Sprintf("Dừng hàng loạt: đã tắt %d máy.", stopped)
		if offline > 0 {
			msg += fmt.Sprintf(" %d máy đang offline sẽ nhận lệnh dừng khi kết nối lại.", offline)
		}
		e.logEvent("", "", "", "STOP_ALL", "OK", msg)
	}
	return stopped, offline
}

func (e *Engine) sleep(ctx context.Context, sec float64) bool {
	return e.sleepFor(ctx, e.secs(sec))
}

func (e *Engine) sleepFor(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func randRange(rng *rand.Rand, lo, hi int) int {
	if hi <= lo {
		return lo
	}
	return lo + rng.Intn(hi-lo+1)
}

func (e *Engine) setState(deviceID, state string) {
	e.store.UpdateDeviceProgress(deviceID, func(d *models.Device) {
		d.CurrentState = state
	})
}

func (e *Engine) logEvent(deviceID, taskID string, p models.Platform, action, status, msg string) {
	e.store.AddTelemetry(models.TelemetryLog{
		ID:       fmt.Sprintf("tel_%d", time.Now().UnixNano()),
		DeviceID: deviceID,
		TaskID:   taskID,
		Platform: p,
		Action:   action,
		Status:   status,
		Message:  msg,
	})
}

// pollSec is the Shortcuts poll interval set on the dashboard. It is sent
// as next_poll_sec with every command, and the iPhone also uses the last
// value it received for its idle "wait" answers.
func (e *Engine) pollSec() int {
	p := e.store.GetSettings().DefaultPollSec
	if p < 2 || p > 60 {
		return 6
	}
	return p
}

// ackTimeout is how long Shortcuts may take to pick up a command.
func (e *Engine) ackTimeout() time.Duration {
	poll := e.store.GetSettings().DefaultPollSec
	return e.secs(float64(max(minAckTimeoutSec, 3*poll+10)))
}

// staleAfter is how long without a /next-action poll before the Shortcuts
// loop on the iPhone is considered stopped.
func (e *Engine) staleAfter() time.Duration {
	poll := e.store.GetSettings().DefaultPollSec
	return e.secs(float64(max(minStaleAfterSec, 2*poll+20)))
}

type dispatchResult int

const (
	dispatchOK dispatchResult = iota
	dispatchNoAck
	dispatchSendFailed
	dispatchOffline
	dispatchCancelled
)

// waitOnline gives a dropped WebSocket offlineGraceSec to come back.
func (e *Engine) waitOnline(ctx context.Context, deviceID string) dispatchResult {
	deadline := time.Now().Add(e.secs(offlineGraceSec))
	for !e.hub.IsOnline(deviceID) {
		if time.Now().After(deadline) {
			return dispatchOffline
		}
		if !e.sleep(ctx, 2) {
			return dispatchCancelled
		}
	}
	return dispatchOK
}

// waitForShortcut holds the worker while the Shortcuts loop on an ACK-capable
// iPhone is not polling, instead of racing ahead with commands nobody reads.
// It returns whether the device sends ACKs.
func (e *Engine) waitForShortcut(ctx context.Context, deviceID string) (bool, dispatchResult) {
	warned := false
	for {
		if ctx.Err() != nil {
			return false, dispatchCancelled
		}
		if res := e.waitOnline(ctx, deviceID); res != dispatchOK {
			return false, res
		}
		dev, ok := e.store.GetDevice(deviceID)
		if !ok {
			return false, dispatchOffline
		}
		if !dev.SupportsAck {
			return false, dispatchOK
		}
		if !dev.LastShortcutPollAt.IsZero() && time.Since(dev.LastShortcutPollAt) <= e.staleAfter() {
			if warned {
				e.logEvent(deviceID, "", "", "SHORTCUT_RESUMED", "OK", "Shortcuts đã gọi /next-action trở lại, tiếp tục điều phối.")
			}
			return true, dispatchOK
		}
		if !warned {
			last := "chưa từng"
			if !dev.LastShortcutPollAt.IsZero() {
				last = dev.LastShortcutPollAt.Format("15:04:05")
			}
			e.logEvent(deviceID, "", "", "SHORTCUT_STALLED", "WARN",
				fmt.Sprintf("Shortcuts không gọi /next-action (lần cuối: %s). Tạm dừng điều phối, chờ MusicBridgeRunner chạy lại.", last))
			warned = true
		}
		e.setState(deviceID, "Chờ Shortcuts chạy lại")
		if !e.sleep(ctx, stallCheckSec) {
			return false, dispatchCancelled
		}
	}
}

// dispatch sends one command and, when the iPhone supports it, waits until
// Shortcuts has actually picked the command up from the local server.
func (e *Engine) dispatch(ctx context.Context, deviceID string, cmd models.CommandPayload) dispatchResult {
	supportsAck, res := e.waitForShortcut(ctx, deviceID)
	if res != dispatchOK {
		return res
	}

	var ackCh <-chan struct{}
	if supportsAck {
		ackCh = e.hub.ExpectAck(deviceID, cmd.TaskID)
		defer e.hub.CancelAck(deviceID, cmd.TaskID)
	}

	if err := e.hub.SendCommand(deviceID, cmd); err != nil {
		log.Printf("[Scheduler] failed to send %s to %s: %v", cmd.Action, deviceID, err)
		e.logEvent(deviceID, cmd.TaskID, cmd.Platform, "SEND_FAILED", "WARN",
			fmt.Sprintf("Không gửi được lệnh %s: %v", cmd.Action, err))
		if !e.hub.IsOnline(deviceID) {
			return dispatchOffline
		}
		return dispatchSendFailed
	}
	if !supportsAck {
		return dispatchOK
	}

	timeout := e.ackTimeout()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ackCh:
		return dispatchOK
	case <-ctx.Done():
		return dispatchCancelled
	case <-timer.C:
		e.logEvent(deviceID, cmd.TaskID, cmd.Platform, "NO_ACK", "WARN",
			fmt.Sprintf("Shortcuts không lấy lệnh %s sau %s", cmd.Action, timeout.Round(time.Second)))
		return dispatchNoAck
	}
}

type albumOutcome int

const (
	albumDone        albumOutcome = iota
	albumChanged                  // the album was removed from the list mid-play
	albumFailed                   // a command was not delivered or not picked up
	albumSilent                   // the music would not play, even after reopens
	albumStopped                  // worker cancelled or device gone
	albumPlatformOff              // its platform was turned off for the phone mid-play
	albumGroupOff                 // its group was switched off mid-play
	albumProxyDown                // the phone's proxy or VPN failed: hold (proxyhold.go)
)

func outcomeOf(res dispatchResult) albumOutcome {
	switch res {
	case dispatchCancelled, dispatchOffline:
		return albumStopped
	default:
		return albumFailed
	}
}

func (e *Engine) runLoop(ctx context.Context, deviceID string, workerID uint64) {
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	// With RandomAlbumOrder on, each worker starts at its own random album.
	e.store.RandomizeStartAlbum(deviceID, rng)
	defer func() {
		e.mu.Lock()
		// A restart may already have registered a newer worker for this
		// device; only remove our own entry.
		if w, ok := e.workers[deviceID]; ok && w.id == workerID {
			delete(e.workers, deviceID)
		}
		stillOwner := true
		if w, ok := e.workers[deviceID]; ok && w.id != workerID {
			stillOwner = false
		}
		e.mu.Unlock()
		if stillOwner {
			e.store.UpdateDeviceProgress(deviceID, func(d *models.Device) {
				d.WorkerRunning = false
				// The worker may have written a track state after the drop
				// or the Stop.
				if d.StoppedByUser {
					d.CurrentState = "Stopped"
				} else if d.Online {
					d.CurrentState = "Idle"
				} else {
					d.CurrentState = "Offline"
				}
			})
		}
	}()

	// Albums in a row that would not play: each one waits longer before the
	// next, so a phone that cannot play is not hammered.
	silentAlbums := 0
	// Whether the list has no album of the platforms on for this phone, and
	// whether every platform with albums is paused for errors; the log says
	// so once each time it starts.
	noAllowedAlbum := false
	allPaused := false
	// Whether the phone waits for a share (kept exactly, ShortageWait);
	// logged once each time it starts.
	shareWait := false
	// Whether a failed IP change was logged since the last one that worked.
	rotateFailLogged := false
	for {
		if ctx.Err() != nil {
			return
		}

		catalog := e.store.GetCatalog()
		// The albums of the groups switched on: the phone plays only those.
		active := e.store.EnabledCatalog()
		if len(active) == 0 {
			state := "Chờ danh sách album"
			if len(catalog) > 0 && !e.store.AnyGroupEnabled() {
				state = "Chờ bật nhóm album (mọi nhóm đang tắt)"
			}
			e.setState(deviceID, state)
			if !e.sleep(ctx, 10) {
				return
			}
			continue
		}

		dev, ok := e.store.GetDevice(deviceID)
		if !ok {
			return
		}
		if res := e.waitOnline(ctx, deviceID); res != dispatchOK {
			if res == dispatchOffline {
				e.logStoppedOffline(deviceID)
			}
			return
		}

		albumIdx := dev.CurrentAlbumIdx
		if albumIdx < 0 || albumIdx >= len(catalog) || !e.store.GroupEnabled(catalog[albumIdx].GroupID) ||
			!dev.PlatformUsable(catalog[albumIdx].Platform, time.Now()) {
			// Not placed yet, on an album of a group switched off, or
			// its platform is turned off for this phone or paused for
			// errors: move to an album it may play, or wait for a share,
			// the list, the platforms or the end of a pause.
			switch e.store.PlaceDevice(deviceID, rng) {
			case store.Placed:
				continue
			case store.WaitForShare:
				if !shareWait {
					shareWait = true
					e.logEvent(deviceID, "", "", "SHARE_WAIT", "OK",
						fmt.Sprintf("Đang giữ đúng %% (Khi thiếu máy: máy dư chờ): các nhóm và nền tảng máy này phát được (%s) đã đủ máy. Máy chờ tới khi có chỗ (có máy tắt, máy khác sửa xong tài khoản, bật thêm nhóm hoặc đổi %%).",
							strings.Join(usableLabels(dev, active, time.Now()), ", ")))
				}
				e.setState(deviceID, "Chờ suất phát (giữ đúng %, máy dư chờ)")
				if !e.sleep(ctx, 10) {
					return
				}
				continue
			}
			if paused, until := pausedWithAlbums(dev, active, time.Now()); len(paused) > 0 {
				wait := e.ruleSecs(time.Until(until))
				// A pause saved before pauses stopped ending on a timer.
				waitText, state := "tự thử lại sau "+durationText(wait)+", hoặc bấm Đã sửa tài khoản trên dashboard", "tự thử lại sau "+durationText(wait)
				if !until.Before(models.NoRetry) {
					waitText, state = fixWaitText(dev, active, time.Now())
					wait = 10
				}
				if !allPaused {
					allPaused = true
					e.logEvent(deviceID, "", "", "PLATFORMS_ALL_BLOCKED", "WARN",
						fmt.Sprintf("Mọi nền tảng có album của máy này đang tạm ngưng vì lỗi (%s): máy chờ %s.",
							strings.Join(paused, ", "), waitText))
				}
				e.setState(deviceID, "Mọi nền tảng đang lỗi: "+state)
				if !e.sleep(ctx, float64(min(10, max(1, wait)))) {
					return
				}
				continue
			}
			if !noAllowedAlbum {
				noAllowedAlbum = true
				e.logEvent(deviceID, "", "", "NO_ALBUM_FOR_PLATFORMS", "WARN",
					"Danh sách album không có album nào thuộc nền tảng đang bật cho máy này: chờ tới khi thêm album hoặc bật thêm nền tảng.")
			}
			e.setState(deviceID, "Chờ album thuộc nền tảng đang bật cho máy này")
			if !e.sleep(ctx, 10) {
				return
			}
			continue
		}
		noAllowedAlbum = false
		allPaused = false
		shareWait = false
		item := catalog[albumIdx]
		rule := item.Rule
		rule.Normalize(item.Platform)

		// A phone on a proxy that does not work, or whose VPN is not
		// connected, holds: it never plays through its own IP.
		if d, ok := e.store.GetDevice(deviceID); ok && proxyNotReady(d) != "" {
			if !e.holdForProxy(ctx, deviceID, "") {
				return
			}
			continue
		}

		if wait, ok := e.freshIP(ctx, deviceID, item, &rotateFailLogged); !ok {
			if !e.sleep(ctx, wait) {
				return
			}
			continue
		}

		switch e.playAlbum(ctx, rng, deviceID, item, rule) {
		case albumDone:
			silentAlbums = 0
			e.store.AdvanceAlbum(deviceID, item, rng)
			delay := randRange(rng, rule.SwitchDelayMinSec, rule.SwitchDelayMaxSec)
			if delay > 0 {
				e.setState(deviceID, fmt.Sprintf("Nghỉ trước album kế tiếp (%ds)", delay))
				if !e.sleep(ctx, float64(delay)) {
					return
				}
			}
		case albumSilent:
			silentAlbums++
			paused := e.platformSilent(deviceID, item)
			e.store.AdvanceAlbum(deviceID, item, rng)
			if paused {
				// The next album is of another platform (or the phone waits
				// for one): no reason to hold it back.
				silentAlbums = 0
				break
			}
			if wait := silentRetrySec(silentAlbums); wait > 0 {
				e.setState(deviceID, fmt.Sprintf("Nhạc chưa phát được: thử album kế tiếp sau %ds", wait))
				if !e.sleep(ctx, float64(wait)) {
					return
				}
			}
		case albumChanged:
			e.setState(deviceID, "Danh sách album đã thay đổi — chuyển album")
		case albumPlatformOff:
			if !e.pausePlatformOff(ctx, deviceID, item) {
				return
			}
		case albumGroupOff:
			if !e.pauseGroupOff(ctx, deviceID, item) {
				return
			}
		case albumProxyDown:
			// Not the album's fault nor its platform's: hold, then open
			// it again from the start.
			if !e.holdForProxy(ctx, deviceID, item.Title) {
				return
			}
		case albumFailed:
			e.store.RecordAlbumFailure(deviceID)
			if !e.sleep(ctx, failureBackoffSec) {
				return
			}
		case albumStopped:
			// Not cancelled (Stop / restart), so the iPhone stayed offline.
			if ctx.Err() == nil {
				e.logStoppedOffline(deviceID)
			}
			return
		}
	}
}

// platformSilent counts an album that opened but never played against its
// platform on the phone (models.RecordPlatformSilent) and reports whether
// that paused the platform there. Only a phone that reports the playback
// state gets here, and NO_ACK or a stalled Shortcuts never does: those are
// the phone's trouble, not the platform's. The album that failed last time
// failing again is logged (ALBUM_SILENT_AGAIN) and not counted, unless it
// is the platform's only album in the list: then nothing else can tell a
// bad album from a platform that cannot play (one Amazon album on a phone
// logged out of Amazon Music, 06/12/2026), so it counts every time.
func (e *Engine) platformSilent(deviceID string, item models.MediaItem) bool {
	dev, ok := e.store.GetDevice(deviceID)
	if !ok {
		return false
	}
	now := time.Now()
	p := item.Platform
	label := models.PlatformLabel(p)
	album := item.ID
	only := albumsOf(e.store.EnabledCatalog(), p) <= 1
	if only {
		album = "" // counted even when it failed last time
	} else if models.RepeatSilentAlbum(dev.PlatformIssues, p, item.ID) {
		e.logEvent(deviceID, "", p, "ALBUM_SILENT_AGAIN", "WARN",
			fmt.Sprintf("Album '%s' lại không phát, như lần trước: không tính thêm lỗi cho %s, vì có thể chính album này lỗi (không có ở quốc gia của tài khoản, đã bị gỡ). Album này cứ không phát thì kiểm tra hoặc xóa nó ở Danh mục Album.",
				item.Title, label))
		return false
	}
	why := fmt.Sprintf("%d album khác nhau liền mở mà không phát", models.PlatformBlockAfter)
	if only {
		why = fmt.Sprintf("album '%s', album %s duy nhất trong danh sách, %d lần liền mở mà không phát", item.Title, label, models.PlatformBlockAfter)
	}
	if old, had := dev.IssueFor(p); had && old.Level > 0 && !now.Before(old.BlockedUntil) {
		why = "album thử sau khi bấm Đã sửa tài khoản vẫn không phát"
	}
	why += fmt.Sprintf(" (có thể tài khoản %s bị đăng xuất hoặc hết gói, lỗi mạng, hoặc app không mở được)", label)
	if hint := e.store.PlatformHint(deviceID, p, now); hint != "" {
		why += ". iPhone báo: " + hint
	}
	iss, paused := e.store.RecordPlatformSilent(deviceID, p, album, why, now)
	if !paused {
		return false
	}
	e.logEvent(deviceID, "", p, "PLATFORM_BLOCKED", "WARN",
		fmt.Sprintf("Ngừng mở album %[1]s trên máy này, không tự thử lại (lần %[2]d): %[3]s. Máy phát các nền tảng khác. Kiểm tra tài khoản %[1]s trên iPhone (đăng nhập lại), rồi bấm \"Đã sửa tài khoản\" ở mục iPhone cần kiểm tra tài khoản trên dashboard.",
			label, iss.Level, why))
	return true
}

// notePlaying clears the album's platform of errors on the phone the first
// time the music is seen playing during the album: the platform works.
func (e *Engine) notePlaying(deviceID string, run *albumRun) {
	if run.played {
		return
	}
	dev, ok := e.store.GetDevice(deviceID)
	if !ok || !dev.Online || !dev.SupportsPlayback || dev.PlaybackState != models.PlaybackPlaying {
		return
	}
	run.played = true
	if iss, wasPaused := e.store.PlatformPlayed(deviceID, run.item.Platform); wasPaused {
		e.logEvent(deviceID, run.task, run.item.Platform, "PLATFORM_RECOVERED", "OK",
			fmt.Sprintf("%s phát lại được trên máy này (album '%s') sau %d lần tạm ngưng: bỏ khỏi danh sách nền tảng lỗi.",
				models.PlatformLabel(run.item.Platform), run.item.Title, iss.Level))
	}
}

// neverPlayed reports whether an album's listening time ran out without its
// music ever playing: the phone reports the playback state and says paused,
// the operator did not pause it from the dashboard, and the album had at
// least reopenAfterSec since it opened to start. listen gives an album up
// (MUSIC_STILL_STOPPED) only after maxReopens reopens of reopenAfterSec
// each, which albums of 1–2 tracks of about 20 s never reach: on 06/12/2026
// a logged-out Amazon Music opened its album again and again, each time
// "completed", and its platform was never paused.
func (e *Engine) neverPlayed(deviceID string, run *albumRun) bool {
	e.notePlaying(deviceID, run)
	if run.played {
		return false
	}
	dev, ok := e.store.GetDevice(deviceID)
	if !ok || !dev.Online || !dev.SupportsPlayback || dev.PlaybackState != models.PlaybackPaused ||
		dev.ManualPauseAt.After(run.openedAt) {
		return false
	}
	return time.Since(run.openedAt) >= e.secs(reopenAfterSec)
}

// usableLabels lists the platforms of the albums in catalog that the phone
// may play at now (labels, in list order).
func usableLabels(dev *models.Device, catalog []models.MediaItem, now time.Time) []string {
	var labels []string
	seen := map[models.Platform]bool{}
	for _, item := range catalog {
		if p := item.Platform; !seen[p] && dev.PlatformUsable(p, now) {
			seen[p] = true
			labels = append(labels, models.PlatformLabel(p))
		}
	}
	return labels
}

// neverPlayedSoFar reports whether the phone says the music has not played
// at all since the album opened (app v4.2+): then its tracks are no
// listens. Phones that cannot report the playback state count every track.
func (e *Engine) neverPlayedSoFar(deviceID string, run *albumRun) bool {
	e.notePlaying(deviceID, run)
	if run.played {
		return false
	}
	dev, ok := e.store.GetDevice(deviceID)
	return ok && dev.SupportsPlayback && dev.PlaybackState == models.PlaybackPaused
}

// albumsOf counts the albums of p in the list.
func albumsOf(catalog []models.MediaItem, p models.Platform) int {
	n := 0
	for _, item := range catalog {
		if item.Platform == p {
			n++
		}
	}
	return n
}

// pausedWithAlbums lists the platforms the phone has albums of in the list,
// turned on but paused for errors at now (labels, in list order), and when
// the first of those pauses ends.
func pausedWithAlbums(dev *models.Device, catalog []models.MediaItem, now time.Time) ([]string, time.Time) {
	var labels []string
	var first time.Time
	seen := map[models.Platform]bool{}
	for _, item := range catalog {
		p := item.Platform
		if seen[p] || !dev.PlatformOn(p) || !dev.PlatformBlocked(p, now) {
			continue
		}
		seen[p] = true
		labels = append(labels, models.PlatformLabel(p))
		if iss, _ := dev.IssueFor(p); first.IsZero() || iss.BlockedUntil.Before(first) {
			first = iss.BlockedUntil
		}
	}
	return labels, first
}

// fixWaitText says what the phone waits for when every platform it has
// albums of is paused with no end: the operator to fix an account ("Đã sửa
// tài khoản"), an app to be installed, or either. It returns the log text
// and the device state.
func fixWaitText(dev *models.Device, catalog []models.MediaItem, now time.Time) (string, string) {
	forApp, forFix := false, false
	for _, item := range catalog {
		if iss, ok := dev.IssueFor(item.Platform); ok && dev.PlatformOn(item.Platform) && dev.PlatformBlocked(item.Platform, now) {
			if iss.WaitsForApp() {
				forApp = true
			} else {
				forFix = true
			}
		}
	}
	switch {
	case forApp && forFix:
		return "tới khi cài app nhạc trên iPhone, hoặc sửa tài khoản rồi bấm Đã sửa tài khoản trên dashboard", "chờ cài app hoặc sửa tài khoản"
	case forApp:
		return "tới khi cài app nhạc trên iPhone", "chờ cài app nhạc trên iPhone"
	default:
		return "tới khi sửa tài khoản trên iPhone rồi bấm Đã sửa tài khoản trên dashboard", "chờ sửa tài khoản (bấm Đã sửa tài khoản)"
	}
}

// ruleSecs turns a real duration into rule seconds (Engine.unit), rounded
// up, at least 0.
func (e *Engine) ruleSecs(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	return int((d + e.unit - 1) / e.unit)
}

// durationText says a number of seconds in words: "45 giây", "30 phút",
// "1 giờ 30 phút".
func durationText(sec int) string {
	switch {
	case sec < 60:
		return fmt.Sprintf("%d giây", sec)
	case sec < 3600:
		return fmt.Sprintf("%d phút", (sec+59)/60)
	}
	h, m := sec/3600, (sec%3600+59)/60
	if m == 60 {
		h, m = h+1, 0
	}
	if m == 0 {
		return fmt.Sprintf("%d giờ", h)
	}
	return fmt.Sprintf("%d giờ %d phút", h, m)
}

// silentRetrySec is the wait before the next album after n albums in a row
// would not play: none after the first (the album already got its reopens),
// then 30s, 60s, 120s... up to silentRetryMaxSec.
func silentRetrySec(n int) int {
	if n <= 1 {
		return 0
	}
	wait := 30
	for i := 2; i < n && wait < silentRetryMaxSec; i++ {
		wait *= 2
	}
	return min(wait, silentRetryMaxSec)
}

// logStoppedOffline says why a worker ended on its own: the iPhone stayed
// offline longer than offlineGraceSec. Without it the dashboard just showed
// the worker off, with nothing in the log.
func (e *Engine) logStoppedOffline(deviceID string) {
	msg := fmt.Sprintf("iPhone mất kết nối quá %ds nên tạm ngừng điều phối máy này. ", offlineGraceSec)
	if dev, ok := e.store.GetDevice(deviceID); ok && dev.Enabled {
		msg += "Máy đang bật: sẽ tự phát lại khi kết nối lại."
	} else {
		msg += "Khi máy kết nối lại, bật lại máy trên dashboard."
	}
	e.logEvent(deviceID, "", "", "WORKER_STOPPED_OFFLINE", "WARN", msg)
}

// albumRun is one album being played on one phone.
type albumRun struct {
	item       models.MediaItem
	task       string
	nextTaskID func(models.ActionType) string
	// link is what open_url sends (launchLink), and playsOnOpen whether
	// opening it starts the music, so no Play is pressed after it.
	link        string
	playsOnOpen bool
	// checkStart: link is a Spotify play link, which Spotify now and then
	// ignores, so confirmStart looks whether the music started.
	checkStart bool
	// When the album was opened: a pause pressed on the dashboard after it
	// keeps the engine from reopening the album.
	openedAt time.Time
	// When the engine last did something meant to leave music playing
	// (opened the album, pressed Play). Music paused since then, for
	// longer than reopenAfterSec, stopped on its own.
	wantPlayingSince time.Time
	reopens          int
	// played: the music was seen playing during this album, and the
	// platform's errors on the phone were cleared.
	played bool
}

// pressPlay starts an album the iOS app cannot start itself. The link only
// shows the album page for Amazon links that are no app link and Spotify
// albums whose play link could not be looked up, and YouTube links may
// leave the player paused (YouTube playlists open as watch?list=, at their
// first track, see models.LaunchURL): they need Play, which the app presses
// only while nothing is playing. Apple Music
// albums (the app, v4.3+), Amazon Music app links and Spotify play links
// start by themselves (run.playsOnOpen). Apps that cannot report the
// playback state would get a blind toggle, so they get nothing.
func (e *Engine) pressPlay(ctx context.Context, deviceID string, run *albumRun, supportsPlayback bool) (albumOutcome, bool) {
	if run.playsOnOpen || !supportsPlayback {
		return 0, true
	}
	e.setState(deviceID, fmt.Sprintf("Bấm Play (%s)", run.item.Platform))
	if res := e.dispatch(ctx, deviceID, models.CommandPayload{
		TaskID:      run.nextTaskID(models.ActionPlay),
		Action:      models.ActionPlay,
		Platform:    run.item.Platform,
		NextPollSec: e.pollSec(),
	}); res != dispatchOK {
		return outcomeOf(res), false
	}
	if !e.sleep(ctx, afterPlaySec) {
		return albumStopped, false
	}
	return 0, true
}

// launchLink sets the link that opens the album on the phone (run.link),
// whether opening it starts the music (run.playsOnOpen) and whether to check
// that it did (run.checkStart). Spotify albums and playlists get a play link
// (looked up once per album, see SpotifyLinks); when the lookup fails they
// open as they are, show the album page and get Play as before.
func (e *Engine) launchLink(ctx context.Context, deviceID string, run *albumRun) {
	item := run.item
	if item.Platform == models.PlatformSpotify && e.spotify != nil {
		link, err := e.spotify.Link(ctx, item.AlbumURL)
		switch {
		case err == nil && link != "":
			run.link, run.playsOnOpen, run.checkStart = link, true, true
			return
		case err != nil && ctx.Err() == nil:
			e.logEvent(deviceID, run.task, item.Platform, "SPOTIFY_LINK_FAILED", "WARN",
				fmt.Sprintf("Không tìm được bài đầu của album '%s' để Spotify tự phát (%v): mở link gốc và bấm Play.", item.Title, err))
		}
	}
	run.link = models.LaunchURL(item.Platform, item.AlbumURL)
	run.playsOnOpen = models.PlaysOnOpen(item.Platform, item.AlbumURL)
}

// confirmStart sends a Spotify play link again when Spotify ignored it.
// Spotify now and then opens the album page from the link and plays nothing
// (1 open in about 9 on a test iPhone, cause unknown); the same link sent
// again plays. Left to listen, that was about 40 s of silence and a "next"
// could be sent into it. So a phone that still reports paused startCheckSec
// after the link was sent (sentAt) gets it once more, right away. Playing or
// an unknown state (older app, phone offline) counts as started, and a pause
// pressed on the dashboard since sentAt is left alone. The retry does not
// count as a reopen; if it fails too, listen reopens as before.
//
// startCheckSec leaves room for a cold start: Spotify plays about 8 s after
// the link, and the app reports it after 2 readings a second apart.
func (e *Engine) confirmStart(ctx context.Context, deviceID string, run *albumRun, sentAt time.Time) (albumOutcome, bool) {
	if !run.checkStart {
		return 0, true
	}
	deadline := sentAt.Add(e.secs(startCheckSec))
	for {
		dev, ok := e.store.GetDevice(deviceID)
		if !ok || !dev.Online || !dev.SupportsPlayback || dev.PlaybackState != models.PlaybackPaused ||
			dev.ManualPauseAt.After(sentAt) {
			return 0, true
		}
		left := time.Until(deadline)
		if left <= 0 {
			break
		}
		if !e.sleepFor(ctx, min(left, e.secs(1))) {
			return albumStopped, false
		}
	}
	if out, ok := e.albumStillWanted(deviceID, run); !ok {
		return out, false
	}
	e.logEvent(deviceID, run.task, run.item.Platform, "SPOTIFY_START_RETRY", "WARN",
		fmt.Sprintf("Spotify chưa phát %ds sau khi mở album '%s' (Spotify đôi khi bỏ qua link): gửi lại link ngay.",
			startCheckSec, run.item.Title))
	e.setState(deviceID, "Spotify chưa phát: gửi lại link")
	if res := e.dispatch(ctx, deviceID, models.CommandPayload{
		TaskID:      run.nextTaskID(models.ActionOpenURL),
		Action:      models.ActionOpenURL,
		Platform:    run.item.Platform,
		URL:         run.link,
		NextPollSec: e.pollSec(),
	}); res != dispatchOK {
		return outcomeOf(res), false
	}
	// Spotify is open by now: the link plays within about 2 s.
	if !e.sleep(ctx, afterPlaySec) {
		return albumStopped, false
	}
	run.wantPlayingSince = time.Now()
	return 0, true
}

// stoppedFor is how long the music has been paused on its own: 0 while it
// plays, while the state is unknown (older app, phone offline) and after a
// pause pressed on the dashboard during this album.
func (e *Engine) stoppedFor(deviceID string, run *albumRun) time.Duration {
	dev, ok := e.store.GetDevice(deviceID)
	if !ok || !dev.Online || !dev.SupportsPlayback || dev.PlaybackState != models.PlaybackPaused {
		return 0
	}
	if dev.ManualPauseAt.After(run.openedAt) {
		return 0
	}
	since := dev.PlaybackStateAt
	if run.wantPlayingSince.After(since) {
		since = run.wantPlayingSince
	}
	return time.Since(since)
}

// albumStillWanted reports whether the album playing may go on, else why
// not: albumChanged when it left the list, albumGroupOff when its group was
// switched off, albumPlatformOff when its platform was turned off for the
// phone on the dashboard or paused for errors, albumProxyDown when the
// phone's proxy or VPN failed.
func (e *Engine) albumStillWanted(deviceID string, run *albumRun) (albumOutcome, bool) {
	if !e.store.HasCatalogItem(run.item.ID) {
		return albumChanged, false
	}
	if !e.store.GroupEnabled(run.item.GroupID) {
		return albumGroupOff, false
	}
	if dev, ok := e.store.GetDevice(deviceID); ok {
		if !dev.PlatformUsable(run.item.Platform, time.Now()) {
			return albumPlatformOff, false
		}
		if e.proxyLost(dev, time.Now()) != "" {
			return albumProxyDown, false
		}
	}
	return 0, true
}

// pausePlatformOff stops the music of a platform just turned off for the
// phone, so its album does not play on while the next album is chosen, or
// while no album of the platforms left on exists. Only apps that know the
// playback state (v4.2+) get the pause, as for a platform switch; the
// switch before the next album then has nothing left to pause. A platform
// whose app the iPhone says is missing gets no pause: nothing of it plays.
// It reports false when the worker should end (stopped, phone offline).
func (e *Engine) pausePlatformOff(ctx context.Context, deviceID string, item models.MediaItem) bool {
	p := item.Platform
	label := models.PlatformLabel(p)
	dev, ok := e.store.GetDevice(deviceID)
	if !ok {
		return false
	}
	if iss, has := dev.IssueFor(p); has && iss.WaitsForApp() && dev.PlatformOn(p) {
		// No app, so no music of it to stop.
		e.logEvent(deviceID, "", p, "PLATFORM_OFF", "OK", fmt.Sprintf(
			"Bỏ album '%s': iPhone báo chưa cài app %s. Chuyển sang album của nền tảng khác.", item.Title, label))
		return true
	}
	msg := fmt.Sprintf("Đã tắt %s cho máy này trên dashboard: dừng album '%s'", label, item.Title)
	if dev.PlatformOn(p) {
		msg = fmt.Sprintf("%s đang tạm ngưng vì lỗi trên máy này: dừng album '%s'", label, item.Title)
	}
	if dev.SupportsPlayback {
		e.setState(deviceID, fmt.Sprintf("Tắt nhạc %s (nền tảng vừa bị tắt cho máy này)", label))
		res := e.dispatch(ctx, deviceID, models.CommandPayload{
			TaskID:      fmt.Sprintf("platform_off_%s_%d", p, time.Now().UnixNano()),
			Action:      models.ActionPause,
			Platform:    p,
			NextPollSec: e.pollSec(),
		})
		switch res {
		case dispatchOK:
			e.store.UpdateDeviceProgress(deviceID, func(d *models.Device) {
				if d.LastPlatform == p {
					d.LastPlatform = "" // paused: the next album need not pause it again
				}
			})
			msg += ", đã tắt nhạc " + label
		case dispatchCancelled, dispatchOffline:
			if ctx.Err() == nil {
				e.logStoppedOffline(deviceID)
			}
			return false
		}
	}
	e.logEvent(deviceID, "", p, "PLATFORM_OFF", "OK", msg+" và chuyển sang album của nền tảng khác.")
	return true
}

// pauseGroupOff stops the music of an album whose group was just switched
// off, so it does not play on while the phone moves to a group still on
// (or waits, with none on). Only apps that know the playback state (v4.2+)
// get the pause, as for a platform turned off. It reports false when the
// worker should end (stopped, phone offline).
func (e *Engine) pauseGroupOff(ctx context.Context, deviceID string, item models.MediaItem) bool {
	dev, ok := e.store.GetDevice(deviceID)
	if !ok {
		return false
	}
	name := item.GroupID
	if g, ok := e.store.GetGroup(item.GroupID); ok {
		name = g.Name
	}
	msg := fmt.Sprintf("Nhóm '%s' vừa bị tắt: dừng album '%s'", name, item.Title)
	if dev.SupportsPlayback {
		label := models.PlatformLabel(item.Platform)
		e.setState(deviceID, fmt.Sprintf("Tắt nhạc %s (nhóm '%s' vừa bị tắt)", label, name))
		res := e.dispatch(ctx, deviceID, models.CommandPayload{
			TaskID:      fmt.Sprintf("group_off_%s_%d", item.Platform, time.Now().UnixNano()),
			Action:      models.ActionPause,
			Platform:    item.Platform,
			NextPollSec: e.pollSec(),
		})
		switch res {
		case dispatchOK:
			e.store.UpdateDeviceProgress(deviceID, func(d *models.Device) {
				if d.LastPlatform == item.Platform {
					d.LastPlatform = "" // paused: the next album need not pause it again
				}
			})
			msg += ", đã tắt nhạc " + label
		case dispatchCancelled, dispatchOffline:
			if ctx.Err() == nil {
				e.logStoppedOffline(deviceID)
			}
			return false
		}
	}
	e.logEvent(deviceID, "", item.Platform, "GROUP_OFF", "OK", msg+" và chuyển sang nhóm đang bật khác.")
	return true
}

// reopen opens the album again after the music stopped on its own: a music
// app closed from the app switcher, a phone call, an album that played out.
// Opening the link starts the music app again even when it was closed, and
// Apple Music (app v4.3+), Amazon app links and Spotify play links play the
// album from the start, and so do YouTube playlists (watch?list= links,
// with Play pressed if they stay paused); a Spotify play link that Spotify
// ignores is sent again (confirmStart).
func (e *Engine) reopen(ctx context.Context, deviceID string, run *albumRun, pausedFor time.Duration) (albumOutcome, bool) {
	run.reopens++
	e.logEvent(deviceID, run.task, run.item.Platform, "MUSIC_REOPENED", "WARN",
		fmt.Sprintf("Nhạc dừng ngoài ý muốn %ds (app nhạc bị tắt, cuộc gọi, hết album...): mở lại album '%s' (lần %d/%d).",
			int(pausedFor/e.unit), run.item.Title, run.reopens, maxReopens))
	e.setState(deviceID, fmt.Sprintf("Nhạc dừng: mở lại album (lần %d/%d)", run.reopens, maxReopens))
	if res := e.dispatch(ctx, deviceID, models.CommandPayload{
		TaskID:      run.nextTaskID(models.ActionOpenURL),
		Action:      models.ActionOpenURL,
		Platform:    run.item.Platform,
		URL:         run.link,
		NextPollSec: e.pollSec(),
	}); res != dispatchOK {
		return outcomeOf(res), false
	}
	sentAt := time.Now()
	if !e.sleep(ctx, launchSettleSec) {
		return albumStopped, false
	}
	if out, ok := e.pressPlay(ctx, deviceID, run, true); !ok {
		return out, false
	}
	run.wantPlayingSince = time.Now()
	return e.confirmStart(ctx, deviceID, run, sentAt)
}

// listen lets the music play for sec. When the app reports the playback
// state, music paused on its own for reopenAfterSec gets the album opened
// again and the time starts over; after maxReopens the album is given up
// (albumSilent) and the next one is tried. state is the dashboard line to
// show again afterwards.
func (e *Engine) listen(ctx context.Context, deviceID string, run *albumRun, sec int, state string) (albumOutcome, bool) {
	end := time.Now().Add(e.secs(float64(sec)))
	for {
		left := time.Until(end)
		if left <= 0 {
			return 0, true
		}
		if !e.sleepFor(ctx, min(left, e.secs(reopenCheckSec))) {
			return albumStopped, false
		}
		if out, ok := e.albumStillWanted(deviceID, run); !ok {
			return out, false
		}
		e.notePlaying(deviceID, run)
		paused := e.stoppedFor(deviceID, run)
		if paused < e.secs(reopenAfterSec) {
			continue
		}
		// Music stopped on its own: a proxy that does not work explains it.
		if e.proxyBroken(ctx, deviceID) {
			return albumProxyDown, false
		}
		if run.reopens >= maxReopens {
			e.logEvent(deviceID, run.task, run.item.Platform, "MUSIC_STILL_STOPPED", "WARN",
				fmt.Sprintf("Nhạc vẫn dừng sau %d lần mở lại album '%s': chuyển sang album kế tiếp và thử tiếp. Nếu cứ lặp lại, kiểm tra iPhone (app nhạc, tài khoản, mạng).",
					maxReopens, run.item.Title))
			return albumSilent, false
		}
		if out, ok := e.reopen(ctx, deviceID, run, paused); !ok {
			return out, false
		}
		e.setState(deviceID, state)
		end = time.Now().Add(e.secs(float64(sec)))
	}
}

func (e *Engine) playAlbum(ctx context.Context, rng *rand.Rand, deviceID string, item models.MediaItem, rule models.PlaybackRule) albumOutcome {
	albumTask := fmt.Sprintf("task_%s_%d", item.ID, time.Now().UnixNano())
	seq := 0
	nextTaskID := func(action models.ActionType) string {
		seq++
		return fmt.Sprintf("%s_%s_%d", albumTask, action, seq)
	}
	run := &albumRun{item: item, task: albumTask, nextTaskID: nextTaskID}
	e.launchLink(ctx, deviceID, run)
	if ctx.Err() != nil {
		return albumStopped
	}

	openCmd := models.CommandPayload{
		TaskID:      nextTaskID(models.ActionOpenURL),
		Action:      models.ActionOpenURL,
		Platform:    item.Platform,
		URL:         run.link,
		NextPollSec: e.pollSec(),
	}

	dev, _ := e.store.GetDevice(deviceID)

	// Opening a link does not stop the app that is playing: switching to
	// another platform would leave the old album playing under the new
	// album page, and the Play below would find music playing and do
	// nothing. Pause the old app first. Only apps that know the playback
	// state (v4.2+) get it: on older apps it becomes a blind toggle, which
	// could start music that was paused.
	if prev := dev.LastPlatform; dev.SupportsPlayback && prev != "" && prev != item.Platform {
		e.setState(deviceID, fmt.Sprintf("Tắt nhạc %s trước khi chuyển sang %s", prev, item.Platform))
		if res := e.dispatch(ctx, deviceID, models.CommandPayload{
			TaskID:      nextTaskID(models.ActionPause),
			Action:      models.ActionPause,
			Platform:    prev,
			NextPollSec: e.pollSec(),
		}); res != dispatchOK {
			return outcomeOf(res)
		}
		e.logEvent(deviceID, albumTask, prev, "PLATFORM_SWITCH", "OK",
			fmt.Sprintf("Chuyển nền tảng: đã tắt nhạc %s trước khi mở album '%s' (%s)", prev, item.Title, item.Platform))
		if !e.sleep(ctx, switchPauseSec) {
			return albumStopped
		}
	}

	// The proxy or VPN may have failed since runLoop looked: hold
	// (runLoop) rather than open the album through the phone's own IP.
	if d, ok := e.store.GetDevice(deviceID); ok && proxyNotReady(d) != "" {
		return albumProxyDown
	}

	e.store.UpdateDeviceProgress(deviceID, func(d *models.Device) {
		d.CurrentTitle = item.Title
		d.CurrentState = fmt.Sprintf("Đang gửi lệnh mở album (%s)", item.Platform)
	})
	if res := e.dispatch(ctx, deviceID, openCmd); res != dispatchOK {
		return outcomeOf(res)
	}
	// An iPhone without the app of this platform (app v4.6) does not open
	// the link: it says the app is missing, then ACKs. Nothing opened, so
	// no Play either: it would start whatever played there last.
	if out, ok := e.albumStillWanted(deviceID, run); !ok {
		return out
	}
	run.openedAt = time.Now()

	minTracks, maxTracks := rule.TrackRange(item.TotalTracks)
	tracks := randRange(rng, minTracks, maxTracks)
	// By ID, not index: the list may have been replaced since runLoop read
	// it, and an index from the old list would undo the new placement.
	e.store.PointAtAlbum(deviceID, item.ID)
	e.store.UpdateDeviceProgress(deviceID, func(d *models.Device) {
		d.CurrentTrackNum = 1
		d.CurrentTracks = tracks
		d.CurrentTitle = item.Title
		d.CurrentState = fmt.Sprintf("Launching (%s)", item.Platform)
		d.ConsecutiveFails = 0
		d.LastPlatform = item.Platform
	})

	if !e.sleep(ctx, launchSettleSec) {
		return albumStopped
	}

	if out, ok := e.pressPlay(ctx, deviceID, run, dev.SupportsPlayback); !ok {
		return out
	}
	run.wantPlayingSince = time.Now()
	if out, ok := e.confirmStart(ctx, deviceID, run, run.openedAt); !ok {
		return out
	}

	fullListens := 0
	for t := 1; t <= tracks; t++ {
		if out, ok := e.albumStillWanted(deviceID, run); !ok {
			return out
		}

		full := rng.Float64() < *rule.FullListenProb
		var listenSec int
		label := ""
		if full {
			listenSec = randRange(rng, rule.FullListenMinSec, rule.FullListenMaxSec)
			label = ", nghe trọn"
			fullListens++
		} else {
			listenSec = randRange(rng, rule.MinListenSec, rule.MaxListenSec)
		}

		playingState := fmt.Sprintf("Playing Track %d/%d (%ds%s)", t, tracks, listenSec, label)
		e.store.UpdateDeviceProgress(deviceID, func(d *models.Device) {
			d.CurrentTrackNum = t
			d.CurrentState = playingState
		})

		if rng.Float64() < rule.PauseProbability && listenSec > 20 {
			firstHalf := listenSec / 2
			if out, ok := e.listen(ctx, deviceID, run, firstHalf, playingState); !ok {
				return out
			}
			// Explicit pause/play: an app that knows the playback state only
			// presses Play/Pause when needed, so a missed toggle cannot leave
			// the album paused. Older apps get play_pause (see Hub.SendCommand).
			if res := e.dispatch(ctx, deviceID, models.CommandPayload{
				TaskID:      nextTaskID(models.ActionPause),
				Action:      models.ActionPause,
				Platform:    item.Platform,
				NextPollSec: e.pollSec(),
			}); res != dispatchOK {
				return outcomeOf(res)
			}

			pauseSec := randRange(rng, rule.PauseMinSec, rule.PauseMaxSec)
			e.setState(deviceID, fmt.Sprintf("Paused (%ds)", pauseSec))
			if !e.sleep(ctx, float64(pauseSec)) {
				return albumStopped
			}

			if res := e.dispatch(ctx, deviceID, models.CommandPayload{
				TaskID:      nextTaskID(models.ActionPlay),
				Action:      models.ActionPlay,
				Platform:    item.Platform,
				NextPollSec: e.pollSec(),
			}); res != dispatchOK {
				return outcomeOf(res)
			}
			run.wantPlayingSince = time.Now()
			resumedState := fmt.Sprintf("Resumed Track %d/%d", t, tracks)
			e.setState(deviceID, resumedState)

			if out, ok := e.listen(ctx, deviceID, run, listenSec-firstHalf, resumedState); !ok {
				return out
			}
		} else if out, ok := e.listen(ctx, deviceID, run, listenSec, playingState); !ok {
			return out
		}
		// The track played its whole listening time: one listen. An album
		// whose music never played counts none.
		if !e.neverPlayedSoFar(deviceID, run) {
			e.store.AddListen(item.Platform, time.Now())
		}

		if t < tracks {
			if res := e.dispatch(ctx, deviceID, models.CommandPayload{
				TaskID:      nextTaskID(models.ActionNext),
				Action:      models.ActionNext,
				Platform:    item.Platform,
				NextPollSec: e.pollSec(),
			}); res != dispatchOK {
				return outcomeOf(res)
			}
			if !e.sleep(ctx, afterNextSec) {
				return albumStopped
			}
		}
	}

	of := ""
	if item.TotalTracks > 0 {
		of = fmt.Sprintf("/%d", item.TotalTracks)
	}
	if e.neverPlayed(deviceID, run) {
		if e.proxyBroken(ctx, deviceID) {
			return albumProxyDown
		}
		e.logEvent(deviceID, albumTask, item.Platform, "ALBUM_NOT_PLAYED", "WARN",
			fmt.Sprintf("Hết giờ nghe album '%s' (%d%s bài) mà nhạc chưa phát lần nào (iPhone báo nhạc dừng): tính là album không phát. Nếu cứ lặp lại, kiểm tra tài khoản %s trên iPhone.",
				item.Title, tracks, of, models.PlatformLabel(item.Platform)))
		return albumSilent
	}
	e.logEvent(deviceID, albumTask, item.Platform, "ALBUM_COMPLETED", "OK",
		fmt.Sprintf("Hoàn thành album '%s' (%d%s bài, %d bài nghe trọn)", item.Title, tracks, of, fullListens))
	return albumDone
}
