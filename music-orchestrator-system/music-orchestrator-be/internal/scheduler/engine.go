package scheduler

import (
	"context"
	"fmt"
	"log"
	"math/rand"
	"sync"
	"time"

	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
	"music-orchestrator-be/internal/ws"
)

// Timings in "seconds" (scaled by Engine.unit).
const (
	launchSettleSec   = 7  // wait after open_url before the first track counts
	switchPauseSec    = 2  // after pausing the old platform, before opening the new one
	afterPlaySec      = 2  // after pressing Play on a freshly opened album
	afterNextSec      = 2  // gap after a "next" before the next track counts
	failureBackoffSec = 5  // wait before retrying after a failed album start
	offlineGraceSec   = 60 // how long a worker survives a WebSocket drop
	stallCheckSec     = 3  // how often to re-check a stalled Shortcuts loop
	minAckTimeoutSec  = 30
	minStaleAfterSec  = 45
)

type worker struct {
	id     uint64
	cancel context.CancelFunc
}

type Engine struct {
	mu      sync.Mutex
	workers map[string]worker
	nextID  uint64
	store   *store.Store
	hub     *ws.Hub
	// unit is the real length of one rule "second". Tests shrink it.
	unit time.Duration
}

func NewEngine(st *store.Store, hub *ws.Hub) *Engine {
	return &Engine{
		workers: make(map[string]worker),
		store:   st,
		hub:     hub,
		unit:    time.Second,
	}
}

func (e *Engine) secs(n float64) time.Duration {
	return time.Duration(n * float64(e.unit))
}

func (e *Engine) StartDeviceWorker(deviceID string) error {
	if !e.hub.IsOnline(deviceID) {
		return fmt.Errorf("thiết bị %s đang offline", deviceID)
	}
	catalog := e.store.GetCatalog()
	if len(catalog) == 0 {
		return fmt.Errorf("danh sách album đang trống")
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

	e.store.UpdateDeviceProgress(deviceID, func(d *models.Device) {
		d.WorkerRunning = true
		d.CurrentState = "Starting"
		d.ConsecutiveFails = 0
		d.StoppedByUser = false
		d.StopUndelivered = false
	})

	go e.runLoop(ctx, deviceID, w.id)
	return nil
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
		d.StoppedByUser = true
		d.StopUndelivered = !delivered
	})
	return delivered
}

// StopDeviceWorker is the Stop button of one phone (also used when a device
// is deleted).
func (e *Engine) StopDeviceWorker(deviceID string) {
	if e.stopDevice(deviceID) {
		e.logEvent(deviceID, "", "", "STOPPED", "OK", "Đã dừng: lệnh dừng nhạc đã gửi tới iPhone. Máy giữ trạng thái dừng cho tới khi bấm Start.")
	} else {
		e.logEvent(deviceID, "", "", "STOPPED", "WARN", "Đã dừng điều phối, nhưng iPhone đang offline: lệnh dừng nhạc sẽ gửi khi máy kết nối lại.")
	}
}

// AutoStartOnConnect runs when a device connects. A phone stopped from the
// dashboard stays stopped (and gets a stop it missed while offline).
// Otherwise it starts the worker when AutoStartDevices is on and there is
// something to play; a device that comes back after a short drop keeps its
// running worker instead of restarting.
func (e *Engine) AutoStartOnConnect(deviceID string) {
	if dev, ok := e.store.GetDevice(deviceID); ok && dev.StoppedByUser {
		if dev.StopUndelivered && e.sendStop(deviceID) {
			e.store.UpdateDeviceProgress(deviceID, func(d *models.Device) {
				d.StopUndelivered = false
			})
			e.logEvent(deviceID, "", "", "STOP_DELIVERED", "OK", "iPhone đã kết nối lại và nhận lệnh dừng nhạc.")
		}
		return
	}
	if !e.store.GetSettings().AutoStartDevices || len(e.store.GetCatalog()) == 0 {
		return
	}
	e.mu.Lock()
	_, running := e.workers[deviceID]
	e.mu.Unlock()
	if running {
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

// StopAll is Stop for every known phone, logged as one line. It returns how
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
		msg := fmt.Sprintf("Stop All: đã dừng %d máy.", stopped)
		if offline > 0 {
			msg += fmt.Sprintf(" %d máy đang offline sẽ nhận lệnh dừng khi kết nối lại.", offline)
		}
		e.logEvent("", "", "", "STOP_ALL", "OK", msg)
	}
	return stopped, offline
}

func (e *Engine) sleep(ctx context.Context, sec float64) bool {
	timer := time.NewTimer(e.secs(sec))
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
	albumDone    albumOutcome = iota
	albumChanged              // the album was removed from the list mid-play
	albumFailed               // a command was not delivered or not picked up
	albumStopped              // worker cancelled or device gone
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

	for {
		if ctx.Err() != nil {
			return
		}

		catalog := e.store.GetCatalog()
		if len(catalog) == 0 {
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
		if albumIdx < 0 {
			albumIdx = 0
		}
		albumIdx %= len(catalog)
		item := catalog[albumIdx]
		rule := item.Rule
		rule.Normalize(item.Platform)

		switch e.playAlbum(ctx, rng, deviceID, item, rule) {
		case albumDone:
			e.store.AdvanceAlbum(deviceID, item, rng)
			delay := randRange(rng, rule.SwitchDelayMinSec, rule.SwitchDelayMaxSec)
			if delay > 0 {
				e.setState(deviceID, fmt.Sprintf("Nghỉ trước album kế tiếp (%ds)", delay))
				if !e.sleep(ctx, float64(delay)) {
					return
				}
			}
		case albumChanged:
			e.setState(deviceID, "Danh sách album đã thay đổi — chuyển album")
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

// logStoppedOffline says why a worker ended on its own: the iPhone stayed
// offline longer than offlineGraceSec. Without it the dashboard just showed
// the worker off, with nothing in the log.
func (e *Engine) logStoppedOffline(deviceID string) {
	msg := fmt.Sprintf("iPhone mất kết nối quá %ds nên đã dừng điều phối máy này. ", offlineGraceSec)
	if e.store.GetSettings().AutoStartDevices {
		msg += "Máy sẽ tự chạy lại khi kết nối lại."
	} else {
		msg += "Khi máy kết nối lại, bấm Start (hoặc bật Tự động khởi chạy ở tab 4)."
	}
	e.logEvent(deviceID, "", "", "WORKER_STOPPED_OFFLINE", "WARN", msg)
}

func (e *Engine) playAlbum(ctx context.Context, rng *rand.Rand, deviceID string, item models.MediaItem, rule models.PlaybackRule) albumOutcome {
	albumTask := fmt.Sprintf("task_%s_%d", item.ID, time.Now().UnixNano())
	seq := 0
	nextTaskID := func(action models.ActionType) string {
		seq++
		return fmt.Sprintf("%s_%s_%d", albumTask, action, seq)
	}

	openCmd := models.CommandPayload{
		TaskID:      nextTaskID(models.ActionOpenURL),
		Action:      models.ActionOpenURL,
		Platform:    item.Platform,
		URL:         item.AlbumURL,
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

	e.store.UpdateDeviceProgress(deviceID, func(d *models.Device) {
		d.CurrentTitle = item.Title
		d.CurrentState = fmt.Sprintf("Đang gửi lệnh mở album (%s)", item.Platform)
	})
	if res := e.dispatch(ctx, deviceID, openCmd); res != dispatchOK {
		return outcomeOf(res)
	}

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

	// The link only shows the album page. The iOS app (v4.3+) starts Apple
	// Music albums itself; Spotify, Amazon Music and YouTube Music need
	// Play, which the app presses only while nothing is playing.
	if item.Platform != models.PlatformAppleMusic && dev.SupportsPlayback {
		e.setState(deviceID, fmt.Sprintf("Bấm Play (%s)", item.Platform))
		if res := e.dispatch(ctx, deviceID, models.CommandPayload{
			TaskID:      nextTaskID(models.ActionPlay),
			Action:      models.ActionPlay,
			Platform:    item.Platform,
			NextPollSec: e.pollSec(),
		}); res != dispatchOK {
			return outcomeOf(res)
		}
		if !e.sleep(ctx, afterPlaySec) {
			return albumStopped
		}
	}

	fullListens := 0
	for t := 1; t <= tracks; t++ {
		if !e.store.HasCatalogItem(item.ID) {
			return albumChanged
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

		e.store.UpdateDeviceProgress(deviceID, func(d *models.Device) {
			d.CurrentTrackNum = t
			d.CurrentState = fmt.Sprintf("Playing Track %d/%d (%ds%s)", t, tracks, listenSec, label)
		})

		if rng.Float64() < rule.PauseProbability && listenSec > 20 {
			firstHalf := listenSec / 2
			if !e.sleep(ctx, float64(firstHalf)) {
				return albumStopped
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
			e.setState(deviceID, fmt.Sprintf("Resumed Track %d/%d", t, tracks))

			if !e.sleep(ctx, float64(listenSec-firstHalf)) {
				return albumStopped
			}
		} else if !e.sleep(ctx, float64(listenSec)) {
			return albumStopped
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
	e.logEvent(deviceID, albumTask, item.Platform, "ALBUM_COMPLETED", "OK",
		fmt.Sprintf("Hoàn thành album '%s' (%d%s bài, %d bài nghe trọn)", item.Title, tracks, of, fullListens))
	return albumDone
}
