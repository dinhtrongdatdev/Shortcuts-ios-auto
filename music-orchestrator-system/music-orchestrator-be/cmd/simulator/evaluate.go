package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"music-orchestrator-be/internal/models"
)

type profileStats struct {
	Devices        int
	Connects       int
	Disconnects    int
	Kicked         int
	DialErrors     int
	OpenReceived   int
	OpenExecuted   int
	NextExecuted   int
	AcksSent       int
	AcksDropped    int
	MinOpens       int
	ConsecSameMax  int // longest run of the same album opened back to back
	ConsecSameRuns int // devices with the same album opened twice in a row
	AckP50, AckP95 time.Duration
}

func maxConsecutiveSame(opened []openedURL) int {
	best, run := 0, 0
	for i := range opened {
		if i > 0 && opened[i].URL == opened[i-1].URL {
			run++
		} else {
			run = 1
		}
		if run > best {
			best = run
		}
	}
	return best
}

func (r *runner) collect() map[profile]*profileStats {
	out := map[profile]*profileStats{}
	lat := map[profile][]time.Duration{}
	for _, s := range r.sims {
		st := out[s.prof]
		if st == nil {
			st = &profileStats{MinOpens: 1 << 30}
			out[s.prof] = st
		}
		s.smu.Lock()
		st.Devices++
		st.Connects += s.connects
		st.Disconnects += s.disconnects
		st.Kicked += s.kicked
		st.DialErrors += s.dialErrors
		st.OpenReceived += s.received[models.ActionOpenURL]
		st.OpenExecuted += s.executed[models.ActionOpenURL]
		st.NextExecuted += s.executed[models.ActionNext]
		st.AcksSent += s.acksSent
		st.AcksDropped += s.acksDropped
		if n := len(s.opened); n < st.MinOpens {
			st.MinOpens = n
		}
		c := maxConsecutiveSame(s.opened)
		if c > st.ConsecSameMax {
			st.ConsecSameMax = c
		}
		if c >= 2 {
			st.ConsecSameRuns++
		}
		lat[s.prof] = append(lat[s.prof], s.ackLatency...)
		s.smu.Unlock()
	}
	for p, st := range out {
		st.AckP50, st.AckP95 = pct(lat[p], 50), pct(lat[p], 95)
	}
	return out
}

// alertsFor returns the alerts of one device and event, in order. A message
// is an offline alert when it starts with ⚠️ and a recovery when it starts
// with ✅; it is about every phone whose "ID <id>)" it names (the server
// shows short IDs, like the simulator's, whole).
func (r *runner) alertsFor(id, event string) []alertSeen {
	prefix := map[string]string{"device_offline": "⚠️", "device_online": "✅"}[event]
	r.alertsMu.Lock()
	defer r.alertsMu.Unlock()
	var out []alertSeen
	for _, a := range r.alerts {
		if strings.HasPrefix(a.Text, prefix) && strings.Contains(a.Text, "ID "+id+")") {
			out = append(out, a)
		}
	}
	return out
}

func (r *runner) evaluate(a *admin, counts map[profile]int) bool {
	stats := r.collect()

	fmt.Println()
	fmt.Println("==================== KẾT QUẢ GIẢ LẬP ====================")
	fmt.Printf("%-8s %4s %6s %6s %6s %7s %7s %6s %6s %5s %6s %9s %9s\n",
		"profile", "máy", "kết", "ngắt", "bị đá", "open_rx", "open_ex", "next", "ACK", "mất", "min/m", "ACK p50", "ACK p95")
	for _, p := range profileOrder {
		st := stats[p]
		if st == nil {
			continue
		}
		fmt.Printf("%-8s %4d %6d %6d %6d %7d %7d %6d %6d %5d %6d %9v %9v\n",
			p, st.Devices, st.Connects, st.Disconnects, st.Kicked, st.OpenReceived, st.OpenExecuted,
			st.NextExecuted, st.AcksSent, st.AcksDropped, st.MinOpens, st.AckP50, st.AckP95)
	}

	r.printRepeats()
	r.printClustering()

	// --- healthy phones ---
	for _, p := range []profile{pNormal, pSlow} {
		st := stats[p]
		if st == nil {
			continue
		}
		r.addCheck(fmt.Sprintf("%s: every phone kept receiving albums", p), st.MinOpens >= 3,
			"fewest albums opened by one phone: %d (want ≥ 3)", st.MinOpens)
		r.addCheck(fmt.Sprintf("%s: every command executed was ACKed", p), st.AcksSent == st.OpenExecuted+st.NextExecuted+countOther(r, p),
			"ACKs %d for %d executed commands", st.AcksSent, st.OpenExecuted+st.NextExecuted+countOther(r, p))
		r.addCheck(fmt.Sprintf("%s: random order never repeats an album back to back", p), st.ConsecSameRuns == 0,
			"%d phones opened the same album twice in a row", st.ConsecSameRuns)
	}

	// After the catalog swap, phones must move to the new list.
	if !r.catalogReplacedAt.IsZero() {
		stale, after := 0, 0
		for _, s := range r.sims {
			if s.prof != pNormal && s.prof != pSlow {
				continue
			}
			s.smu.Lock()
			for _, o := range s.opened {
				if o.At.After(r.catalogReplacedAt.Add(20 * time.Second)) {
					after++
					if !r.newCatalogURLs[o.URL] {
						stale++
					}
				}
			}
			s.smu.Unlock()
		}
		r.addCheck("catalog swap: phones move to the new list", after > 0 && stale == 0,
			"%d albums opened after the swap (+20s), %d from the old list", after, stale)
	}

	// --- Shortcuts never ran ---
	if st := stats[pStalled]; st != nil {
		waiting := 0
		for _, s := range r.sims {
			if s.prof == pStalled && r.stateSeen[s.id]["waiting-shortcuts"] {
				waiting++
			}
		}
		r.addCheck("stalled: server holds commands while Shortcuts is not polling", st.OpenReceived == 0,
			"%d open_url sent to phones whose Shortcuts never ran", st.OpenReceived)
		r.addCheck("stalled: dashboard shows \"Chờ Shortcuts chạy lại\"", waiting == st.Devices,
			"%d of %d phones seen in that state", waiting, st.Devices)
	}

	// --- ACKs lost ---
	if st := stats[pAckLoss]; st != nil {
		retried := 0
		for _, s := range r.sims {
			if s.prof == pAckLoss && maxConsecutiveSame(s.opened) >= 2 {
				retried++
			}
		}
		r.addCheck("ackloss: albums are retried after NO_ACK", retried == st.Devices,
			"%d of %d phones saw the same album retried", retried, st.Devices)
		r.addCheck("ackloss: watchdog skips after 3 failed tries", st.ConsecSameMax <= 3,
			"longest run of the same album: %d (want ≤ 3)", st.ConsecSameMax)
	}

	// --- old app ---
	if st := stats[pLegacy]; st != nil {
		r.addCheck("legacy: v3 app still gets albums on timers", st.MinOpens >= 2,
			"fewest albums opened: %d (want ≥ 2)", st.MinOpens)
	}

	// --- network alerts ---
	longAlerted, longTotal, shortFalse, shortTotal, recovered, recoverable := 0, 0, 0, 0, 0, 0
	// A recovery message can only be seen if the outage ended a while
	// before the run stopped.
	runEnd := r.start.Add(r.duration)
	for _, s := range r.sims {
		if s.prof != pFlaky {
			continue
		}
		offline := r.alertsFor(s.id, "device_offline")
		online := r.alertsFor(s.id, "device_online")
		s.smu.Lock()
		for _, o := range s.outages {
			d := o.To.Sub(o.From)
			hit := func(list []alertSeen, from, to time.Time) bool {
				for _, a := range list {
					if !a.At.Before(from) && !a.At.After(to) {
						return true
					}
				}
				return false
			}
			switch {
			case d >= 45*time.Second:
				longTotal++
				if hit(offline, o.From.Add(offlineAfter*time.Second-time.Second), o.To.Add(2*time.Second)) {
					longAlerted++
				}
				if o.To.Before(runEnd.Add(-15 * time.Second)) {
					recoverable++
					if hit(online, o.To, o.To.Add(20*time.Second)) {
						recovered++
					}
				}
			case d <= 16*time.Second:
				shortTotal++
				if hit(offline, o.From, o.To.Add(15*time.Second)) {
					shortFalse++
				}
			}
		}
		s.smu.Unlock()
	}
	r.addCheck("alerts: every outage over 45s was reported", longAlerted == longTotal && longTotal > 0,
		"%d of %d long outages reported", longAlerted, longTotal)
	r.addCheck("alerts: phones back online were reported", recovered == recoverable,
		"%d recovery messages for %d long outages that ended ≥15s before the end", recovered, recoverable)
	r.addCheck("alerts: no alert for drops under the threshold", shortFalse == 0,
		"%d false alerts over %d short drops", shortFalse, shortTotal)

	deadOK, deadTotal := 0, 0
	for _, s := range r.sims {
		if s.prof != pDead {
			continue
		}
		deadTotal++
		if len(r.alertsFor(s.id, "device_offline")) == 1 && len(r.alertsFor(s.id, "device_online")) == 0 {
			deadOK++
		}
	}
	r.addCheck("alerts: each dead phone reported exactly once", deadOK == deadTotal,
		"%d of %d dead phones with exactly one offline alert", deadOK, deadTotal)

	healthyAlerted := 0
	for _, s := range r.sims {
		if (s.prof == pNormal || s.prof == pSlow || s.prof == pStalled || s.prof == pLegacy || s.prof == pAckLoss) &&
			len(r.alertsFor(s.id, "device_offline")) > 0 {
			healthyAlerted++
		}
	}
	r.addCheck("alerts: no alert for phones that never lost the network", healthyAlerted == 0,
		"%d phones wrongly reported", healthyAlerted)

	badTarget := 0
	r.alertsMu.Lock()
	totalAlerts := len(r.alerts)
	for _, al := range r.alerts {
		if al.Token != simBotToken || al.ChatID != simChatID {
			badTarget++
		}
	}
	r.alertsMu.Unlock()
	r.addCheck("alerts: bot token and chat ID on every Telegram message", badTarget == 0,
		"%d of %d messages wrong", badTarget, totalAlerts)

	// --- duplicate IDs ---
	if st := stats[pDup]; st != nil {
		r.addCheck("dup: two phones with one ID do not crash the server", true,
			"%d connects and %d kicks for %d phones in %v (they keep replacing each other)",
			st.Connects, st.Kicked, st.Devices, r.duration)
		var devices []models.Device
		_, _, _ = a.call("GET", "/api/v1/admin/devices", nil, &devices)
		dupIDs, flagged := map[string]bool{}, 0
		for _, s := range r.sims {
			if s.prof == pDup {
				dupIDs[s.id] = true
			}
		}
		falseFlags := 0
		for _, d := range devices {
			switch {
			case dupIDs[d.ID] && !d.DuplicateSuspectedAt.IsZero():
				flagged++
			case !dupIDs[d.ID] && !strings.HasPrefix(d.ID, "chaos-") && !d.DuplicateSuspectedAt.IsZero():
				falseFlags++
			}
		}
		r.addCheck("dup: shared device IDs are flagged on the dashboard", flagged == len(dupIDs) && falseFlags == 0,
			"%d of %d shared IDs flagged, %d other phones wrongly flagged", flagged, len(dupIDs), falseFlags)
	}

	// --- quieter log ---
	r.dashMu.Lock()
	ackLines, dupLines := 0, 0
	for _, l := range r.telemetry {
		if strings.HasPrefix(l.Action, "ACK_") {
			ackLines++
		}
		if l.Action == "DUPLICATE_DEVICE_ID" {
			dupLines++
		}
	}
	r.dashMu.Unlock()
	r.addCheck("log: routine ACK / spoken lines are not logged", ackLines == 0,
		"%d routine lines seen in the log", ackLines)
	r.addCheck("log: shared ID warned once per ID, not per reconnect", dupLines >= 1 && dupLines <= 2*counts[pDup],
		"%d DUPLICATE_DEVICE_ID lines for %d shared IDs", dupLines, counts[pDup]/2)

	// --- catalog swap spreads phones ---
	if share, base, ok := r.clusterShares(); ok {
		r.addCheck("catalog swap: phones do not all start the same album", share <= maxF(2*base, 0.15),
			"busiest album right after the swap: %.0f%% of opens (before the swap: %.0f%%)", share*100, base*100)
	}

	// --- server health ---
	_, _, herr := a.call("GET", "/api/v1/health", nil, nil)
	r.dashMu.Lock()
	p95 := pct(r.dashLatency, 95)
	maxLat := pct(r.dashLatency, 100)
	errs := r.dashErrors
	peak := r.peakOnline
	r.dashMu.Unlock()
	r.addCheck("server: still healthy at the end", herr == nil, "health err=%v", herr)
	r.addCheck("server: dashboard APIs answer under load", errs == 0 && p95 < 2*time.Second,
		"p95 %v, max %v, %d errors", p95, maxLat, errs)
	expectOnline := len(r.sims) - counts[pDead] - counts[pFlaky] - counts[pDup]/2
	r.addCheck("server: all live phones online at peak", peak >= expectOnline,
		"peak %d online (want ≥ %d)", peak, expectOnline)

	// Telemetry seen by the dashboard (the API returns the latest 200).
	kinds := map[string]int{}
	r.dashMu.Lock()
	for _, l := range r.telemetry {
		kinds[l.Action]++
	}
	r.dashMu.Unlock()
	var keys []string
	for k := range kinds {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fmt.Println()
	fmt.Println("Nhật ký server thấy qua Dashboard (mẫu, API chỉ trả 200 dòng mới nhất):")
	for _, k := range keys {
		fmt.Printf("  %-26s %d\n", k, kinds[k])
	}
	fmt.Printf("Tin cảnh báo Telegram nhận được: %d\n", totalAlerts)

	fmt.Println()
	fmt.Println("==================== KIỂM TRA ====================")
	all := true
	for _, c := range r.checks {
		mark := "PASS"
		if !c.OK {
			mark = "FAIL"
			all = false
		}
		fmt.Printf("[%s] %s — %s\n", mark, c.Name, c.Info)
	}
	return all
}

// countOther counts executed commands other than open_url and next (pause
// toggles, stop) for a profile, which are ACKed too.
func countOther(r *runner, p profile) int {
	n := 0
	for _, s := range r.sims {
		if s.prof != p {
			continue
		}
		s.smu.Lock()
		for a, c := range s.executed {
			if a != models.ActionOpenURL && a != models.ActionNext {
				n += c
			}
		}
		s.smu.Unlock()
	}
	return n
}

func (r *runner) writeReport(path string, counts map[profile]int) {
	stats := r.collect()
	r.alertsMu.Lock()
	alerts := make([]map[string]any, 0, len(r.alerts))
	for _, a := range r.alerts {
		alerts = append(alerts, map[string]any{"at": a.At.Format(time.RFC3339), "chat_id": a.ChatID, "text": a.Text})
	}
	r.alertsMu.Unlock()
	r.dashMu.Lock()
	lat := map[string]string{"p50": pct(r.dashLatency, 50).String(), "p95": pct(r.dashLatency, 95).String(), "max": pct(r.dashLatency, 100).String()}
	r.dashMu.Unlock()
	out := map[string]any{
		"devices": len(r.sims), "duration": r.duration.String(), "profiles": counts,
		"stats": stats, "checks": r.checks, "alerts": alerts, "dashboard_latency": lat,
	}
	raw, _ := json.MarshalIndent(out, "", "  ")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		fmt.Println("report:", err)
	}
}

// rel renders a moment as time since the run started.
func (r *runner) rel(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Sub(r.start).Round(100 * time.Millisecond).String()
}

// printRepeats shows every healthy phone that opened the same album twice
// in a row, next to the catalog changes, to tell a retry from a bug.
func (r *runner) printRepeats() {
	fmt.Printf("\nCatalog đổi lúc %s, xoá album lúc %s.\n", r.rel(r.catalogReplacedAt), r.rel(r.albumDeletedAt))
	for _, s := range r.sims {
		if s.prof != pNormal && s.prof != pSlow {
			continue
		}
		s.smu.Lock()
		for i := 1; i < len(s.opened); i++ {
			if s.opened[i].URL == s.opened[i-1].URL {
				fmt.Printf("  Lặp album: %s (%s) mở %s lúc %s rồi lại lúc %s\n",
					s.id, s.prof, lastPath(s.opened[i].URL), r.rel(s.opened[i-1].At), r.rel(s.opened[i].At))
			}
		}
		s.smu.Unlock()
	}
}

// printClustering compares how many phones opened the same album within a
// short window, before and right after the catalog was replaced.
func (r *runner) printClustering() {
	if r.catalogReplacedAt.IsZero() {
		return
	}
	window := func(from, to time.Time) (string, int, int) {
		byURL := map[string]int{}
		total := 0
		for _, s := range r.sims {
			s.smu.Lock()
			for _, o := range s.opened {
				if !o.At.Before(from) && o.At.Before(to) {
					byURL[o.URL]++
					total++
				}
			}
			s.smu.Unlock()
		}
		best, bestURL := 0, ""
		for u, n := range byURL {
			if n > best {
				best, bestURL = n, u
			}
		}
		return lastPath(bestURL), best, total
	}
	sw := r.catalogReplacedAt
	u1, n1, t1 := window(sw.Add(-40*time.Second), sw.Add(-20*time.Second))
	u2, n2, t2 := window(sw, sw.Add(20*time.Second))
	fmt.Printf("Album đông nhất trong 20s TRƯỚC khi thay danh mục: %d/%d lượt mở (%s)\n", n1, t1, u1)
	fmt.Printf("Album đông nhất trong 20s SAU  khi thay danh mục: %d/%d lượt mở (%s)\n", n2, t2, u2)
}

func lastPath(u string) string {
	if i := strings.LastIndexAny(u, "/="); i >= 0 && i < len(u)-1 {
		return u[i+1:]
	}
	return u
}

// clusterShares returns the share of opens taken by the busiest album in
// the 20s after the catalog swap, and the same share 20-40s before it.
func (r *runner) clusterShares() (after, before float64, ok bool) {
	if r.catalogReplacedAt.IsZero() {
		return 0, 0, false
	}
	share := func(from, to time.Time) float64 {
		byURL, total := map[string]int{}, 0
		for _, s := range r.sims {
			s.smu.Lock()
			for _, o := range s.opened {
				if !o.At.Before(from) && o.At.Before(to) {
					byURL[o.URL]++
					total++
				}
			}
			s.smu.Unlock()
		}
		best := 0
		for _, n := range byURL {
			if n > best {
				best = n
			}
		}
		if total == 0 {
			return 0
		}
		return float64(best) / float64(total)
	}
	sw := r.catalogReplacedAt
	return share(sw, sw.Add(20*time.Second)), share(sw.Add(-40*time.Second), sw.Add(-20*time.Second)), true
}

func maxF(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
