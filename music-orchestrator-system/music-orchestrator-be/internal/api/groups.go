package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
)

// --- Album group endpoints ---

// groupView is a group as the dashboard lists it.
type groupView struct {
	models.AlbumGroup
	// Always set (the stored field is empty for the default, "share").
	ShortageMode   string                  `json:"shortage_mode"`
	Active         bool                    `json:"active"`
	AlbumCount     int                     `json:"album_count"`
	PlatformCounts map[models.Platform]int `json:"platform_counts"`
}

func (h *Handler) groupViews() []groupView {
	active := h.store.ActiveGroup().ID
	counts := map[string]map[models.Platform]int{}
	for _, it := range h.store.GetCatalog() {
		if counts[it.GroupID] == nil {
			counts[it.GroupID] = map[models.Platform]int{}
		}
		counts[it.GroupID][it.Platform]++
	}
	groups := h.store.ListGroups()
	out := make([]groupView, len(groups))
	for i, g := range groups {
		v := groupView{AlbumGroup: g, ShortageMode: g.Mode(), Active: g.ID == active, PlatformCounts: counts[g.ID]}
		if v.PlatformCounts == nil {
			v.PlatformCounts = map[models.Platform]int{}
		}
		for _, n := range v.PlatformCounts {
			v.AlbumCount += n
		}
		out[i] = v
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
// 409 for deleting the group playing, else 400.
func writeGroupError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	switch {
	case errors.Is(err, store.ErrGroupNotFound):
		status = http.StatusNotFound
	case errors.Is(err, store.ErrGroupActive):
		status = http.StatusConflict
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func (h *Handler) ListGroups(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.groupViews())
}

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

// UpdateGroup renames a group and/or sets how it splits phones across
// platforms. Fields left out keep their value. Everything is checked
// before anything changes.
func (h *Handler) UpdateGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Name         *string                  `json:"name"`
		Shares       *map[models.Platform]int `json:"shares"`
		ShortageMode *string                  `json:"shortage_mode"`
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
	shares := before.Shares
	if req.Shares != nil {
		shares = *req.Shares
		if err := models.ValidateShares(shares); err != nil {
			writeGroupError(w, err)
			return
		}
	}
	mode := ""
	if req.ShortageMode != nil {
		mode = *req.ShortageMode
		if !models.ValidShortageMode(mode) {
			writeGroupError(w, fmt.Errorf("Chế độ khi thiếu máy phải là %q hoặc %q", models.ShortageShare, models.ShortageWait))
			return
		}
	}
	if req.Name != nil {
		if _, err := h.store.RenameGroup(id, *req.Name); err != nil {
			writeGroupError(w, err)
			return
		}
	}
	if req.Shares != nil || req.ShortageMode != nil {
		after, err := h.store.SetGroupShares(id, shares, mode)
		if err != nil {
			writeGroupError(w, err)
			return
		}
		if !sameShares(before, after) {
			h.store.AddTelemetry(models.TelemetryLog{
				ID:      fmt.Sprintf("shares_%d", time.Now().UnixNano()),
				Action:  "SHARES_CHANGED",
				Status:  "OK",
				Message: sharesMessage(after),
			})
		}
	}
	v, _ := h.groupView(id)
	writeJSON(w, http.StatusOK, v)
}

func sameShares(a, b models.AlbumGroup) bool {
	if a.Mode() != b.Mode() || len(a.Shares) != len(b.Shares) {
		return false
	}
	for p, v := range a.Shares {
		if b.Shares[p] != v {
			return false
		}
	}
	return true
}

// sharesMessage says, for the log, how a group splits phones now.
func sharesMessage(g models.AlbumGroup) string {
	if !g.SharesOn() {
		return fmt.Sprintf("Nhóm '%s': tắt chia %% theo nền tảng, mỗi máy chọn album ngẫu nhiên trong nhóm.", g.Name)
	}
	var parts []string
	for _, p := range models.AllPlatforms {
		if v := g.Shares[p]; v > 0 {
			parts = append(parts, fmt.Sprintf("%s %d%%", models.PlatformLabel(p), v))
		}
	}
	mode := "chia số máy thiếu sang nền tảng khác"
	if g.Mode() == models.ShortageWait {
		mode = "giữ đúng %, máy dư chờ"
	}
	return fmt.Sprintf("Nhóm '%s': chia máy theo nền tảng %s; khi thiếu máy: %s. Máy áp dụng từ album kế tiếp.", g.Name, strings.Join(parts, ", "), mode)
}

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

// ActivateGroup makes a group the one every phone plays: each phone ends
// the album it is on, then opens albums of the new group.
func (h *Handler) ActivateGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	g, changed, err := h.store.ActivateGroup(id)
	if err != nil {
		writeGroupError(w, err)
		return
	}
	v, _ := h.groupView(id)
	if changed {
		h.store.AddTelemetry(models.TelemetryLog{
			ID:     fmt.Sprintf("group_%d", time.Now().UnixNano()),
			Action: "GROUP_ACTIVATED",
			Status: "OK",
			Message: fmt.Sprintf("Nhóm đang phát: '%s' (%d album). Mỗi máy phát hết album đang nghe rồi chuyển sang album của nhóm này.",
				g.Name, v.AlbumCount),
		})
	}
	writeJSON(w, http.StatusOK, v)
}

// GetAllocation reports how the group playing splits the running phones
// across platforms right now.
func (h *Handler) GetAllocation(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.store.AllocationStatus())
}
