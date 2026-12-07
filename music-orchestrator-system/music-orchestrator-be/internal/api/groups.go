package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
)

// --- Album group endpoints ---

// groupView is a group as the dashboard lists it.
type groupView struct {
	models.AlbumGroup
	AlbumCount     int                     `json:"album_count"`
	PlatformCounts map[models.Platform]int `json:"platform_counts"`
	// PhoneShare is the percent of the playing phones the group gets by its
	// number of albums among the groups switched on (0 when off).
	PhoneShare float64 `json:"phone_share"`
}

func (h *Handler) groupViews() []groupView {
	counts := map[string]map[models.Platform]int{}
	for _, it := range h.store.GetCatalog() {
		if counts[it.GroupID] == nil {
			counts[it.GroupID] = map[models.Platform]int{}
		}
		counts[it.GroupID][it.Platform]++
	}
	groups := h.store.ListGroups()
	out := make([]groupView, len(groups))
	enabledAlbums := 0
	for i, g := range groups {
		v := groupView{AlbumGroup: g, PlatformCounts: counts[g.ID]}
		if v.PlatformCounts == nil {
			v.PlatformCounts = map[models.Platform]int{}
		}
		for _, n := range v.PlatformCounts {
			v.AlbumCount += n
		}
		if g.Enabled {
			enabledAlbums += v.AlbumCount
		}
		out[i] = v
	}
	for i := range out {
		if out[i].Enabled && enabledAlbums > 0 {
			out[i].PhoneShare = math.Round(float64(out[i].AlbumCount)*1000/float64(enabledAlbums)) / 10
		}
	}
	return out
}

func (h *Handler) groupView(id string) (groupView, bool) {
	for _, v := range h.groupViews() {
		if v.ID == id {
			return v, true
		}
	}
	return groupView{}, false
}

// writeGroupError answers a group method's error: 404 for an unknown group,
// else 400.
func writeGroupError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	if errors.Is(err, store.ErrGroupNotFound) {
		status = http.StatusNotFound
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func (h *Handler) ListGroups(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.groupViews())
}

// CreateGroup adds an empty group, switched on.
func (h *Handler) CreateGroup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Dữ liệu không hợp lệ"})
		return
	}
	g, err := h.store.CreateGroup(req.Name)
	if err != nil {
		writeGroupError(w, err)
		return
	}
	v, _ := h.groupView(g.ID)
	writeJSON(w, http.StatusOK, v)
}

// UpdateGroup renames a group, sets how it splits its phones across
// platforms, and/or switches it on or off. Fields left out keep their
// value. Everything is checked before anything changes.
func (h *Handler) UpdateGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Name    *string                  `json:"name"`
		Shares  *map[models.Platform]int `json:"shares"`
		Enabled *bool                    `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Dữ liệu không hợp lệ"})
		return
	}
	before, ok := h.store.GetGroup(id)
	if !ok {
		writeGroupError(w, store.ErrGroupNotFound)
		return
	}
	if req.Shares != nil {
		if err := models.ValidateShares(*req.Shares); err != nil {
			writeGroupError(w, err)
			return
		}
	}
	if req.Name != nil {
		if _, err := h.store.RenameGroup(id, *req.Name); err != nil {
			writeGroupError(w, err)
			return
		}
	}
	if req.Shares != nil {
		after, err := h.store.SetGroupShares(id, *req.Shares)
		if err != nil {
			writeGroupError(w, err)
			return
		}
		if !maps.Equal(before.Shares, after.Shares) {
			h.store.AddTelemetry(models.TelemetryLog{
				ID:      fmt.Sprintf("shares_%d", time.Now().UnixNano()),
				Action:  "SHARES_CHANGED",
				Status:  "OK",
				Message: sharesMessage(after),
			})
		}
	}
	if req.Enabled != nil {
		g, changed, err := h.store.SetGroupEnabled(id, *req.Enabled)
		if err != nil {
			writeGroupError(w, err)
			return
		}
		if changed {
			h.logGroupSwitch(g)
		}
	}
	v, _ := h.groupView(id)
	writeJSON(w, http.StatusOK, v)
}

// logGroupSwitch writes GROUP_ON or GROUP_OFF for a group just switched.
func (h *Handler) logGroupSwitch(g models.AlbumGroup) {
	v, _ := h.groupView(g.ID)
	action, msg := "GROUP_ON", fmt.Sprintf("Bật nhóm '%s' (%d album, khoảng %.1f%% số máy theo số album). Máy nhận album của nhóm từ album kế tiếp.", g.Name, v.AlbumCount, v.PhoneShare)
	if !g.Enabled {
		action, msg = "GROUP_OFF", fmt.Sprintf("Tắt nhóm '%s': máy đang phát album của nhóm dừng ngay và chuyển sang nhóm đang bật khác.", g.Name)
		if !h.store.AnyGroupEnabled() {
			msg = fmt.Sprintf("Tắt nhóm '%s': không còn nhóm nào bật, mọi máy dừng nhạc và chờ bật nhóm.", g.Name)
		}
	}
	h.store.AddTelemetry(models.TelemetryLog{
		ID:      fmt.Sprintf("group_%d", time.Now().UnixNano()),
		Action:  action,
		Status:  "OK",
		Message: msg,
	})
}

// shortageText says a shortage mode in words, for the log.
func shortageText(mode string) string {
	if models.ShortageModeOf(mode) == models.ShortageWait {
		return "giữ đúng %, máy dư chờ"
	}
	return "chia số máy thiếu sang nhóm và nền tảng khác"
}

// sharesMessage says, for the log, how a group splits its phones now.
func sharesMessage(g models.AlbumGroup) string {
	if !g.SharesOn() {
		return fmt.Sprintf("Nhóm '%s': bỏ chia %% theo nền tảng, máy của nhóm chia theo số album từng nền tảng.", g.Name)
	}
	var parts []string
	for _, p := range models.AllPlatforms {
		if v := g.Shares[p]; v > 0 {
			parts = append(parts, fmt.Sprintf("%s %d%%", models.PlatformLabel(p), v))
		}
	}
	return fmt.Sprintf("Nhóm '%s': chia máy của nhóm theo nền tảng %s. Máy áp dụng từ album kế tiếp.", g.Name, strings.Join(parts, ", "))
}

// SetGroupRules gives the albums of a group, or of one platform in it, the
// same playback rule (nhịp phát). Each album keeps its own track total.
// Body: {"rule": PlaybackRule, "platform": "" | "apple_music" | ...}.
func (h *Handler) SetGroupRules(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Rule     models.PlaybackRule `json:"rule"`
		Platform models.Platform     `json:"platform"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Dữ liệu không hợp lệ"})
		return
	}
	g, ok := h.store.GetGroup(id)
	if !ok {
		writeGroupError(w, store.ErrGroupNotFound)
		return
	}
	if req.Platform != "" && !slices.Contains(models.AllPlatforms, req.Platform) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Nền tảng không hợp lệ: " + string(req.Platform)})
		return
	}
	if err := models.ValidateRule(req.Rule); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	rule := req.Rule
	// The form sets a range; the v3 single count must not replace it.
	rule.TracksPerAlbum = rule.MaxTracks
	rule.Normalize("")
	n := h.store.SetGroupPlatformRules(id, req.Platform, rule)
	if n > 0 {
		where := "cả nhóm"
		if req.Platform != "" {
			where = models.PlatformLabel(req.Platform)
		}
		h.store.AddTelemetry(models.TelemetryLog{
			ID:      fmt.Sprintf("rules_%d", time.Now().UnixNano()),
			Action:  "RULES_CHANGED",
			Status:  "OK",
			Message: fmt.Sprintf("Nhóm '%s': nhịp phát mới cho %d album (%s). Áp dụng từ album kế tiếp của mỗi máy.", g.Name, n, where),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"updated": n})
}

// DeleteGroup removes a group and its albums, switched on or not.
func (h *Handler) DeleteGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	g, ok := h.store.GetGroup(id)
	if !ok {
		writeGroupError(w, store.ErrGroupNotFound)
		return
	}
	removed, err := h.store.DeleteGroup(id)
	if err != nil {
		writeGroupError(w, err)
		return
	}
	h.store.AddTelemetry(models.TelemetryLog{
		ID:      fmt.Sprintf("group_%d", time.Now().UnixNano()),
		Action:  "GROUP_DELETED",
		Status:  "OK",
		Message: fmt.Sprintf("Đã xoá nhóm '%s' cùng %d album của nhóm.", g.Name, removed),
	})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id, "albums_removed": removed})
}

// GetAllocation reports how the running phones are split across the
// groups switched on and their platforms right now.
func (h *Handler) GetAllocation(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.store.AllocationStatus())
}

// GetStats reports today's listens (server time), in all and per platform.
func (h *Handler) GetStats(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"listens": h.store.ListensOn(time.Now())})
}
