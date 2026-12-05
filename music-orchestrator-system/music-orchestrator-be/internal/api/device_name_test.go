package api

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"music-orchestrator-be/internal/models"
)

func putDevice(t *testing.T, h *Handler, id, body string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/devices/"+id, strings.NewReader(body))
	req.SetPathValue("id", id)
	h.UpdateDevice(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestUpdateDeviceDisplayName(t *testing.T) {
	h, st := newCatalogHandler(t)
	st.UpsertDevice("ip1", "iPhone", "iOS 17", "")

	code, out := putDevice(t, h, "ip1", `{"display_name":"  Máy 01 \n Kệ A "}`)
	if code != http.StatusOK || out["display_name"] != "Máy 01 Kệ A" || out["name"] != "iPhone" {
		t.Fatalf("rename: %d %v", code, out)
	}
	if dev, _ := st.GetDevice("ip1"); dev.DisplayName != "Máy 01 Kệ A" {
		t.Fatalf("stored display name = %q", dev.DisplayName)
	}

	// Empty goes back to the iPhone's name; the field is left out of the JSON.
	code, out = putDevice(t, h, "ip1", `{"display_name":"   "}`)
	if _, has := out["display_name"]; code != http.StatusOK || has || out["name"] != "iPhone" {
		t.Fatalf("clear: %d %v", code, out)
	}

	for body, want := range map[string]int{
		`{}`:   http.StatusBadRequest, // a typo in the field name must not clear the name
		`nope`: http.StatusBadRequest,
		`{"display_name":"` + strings.Repeat("a", 61) + `"}`: http.StatusBadRequest,
	} {
		if code, out := putDevice(t, h, "ip1", body); code != want {
			t.Errorf("PUT %.30s -> %d %v, want %d", body, code, out, want)
		}
	}
	if code, _ := putDevice(t, h, "gone", `{"display_name":"X"}`); code != http.StatusNotFound {
		t.Errorf("unknown phone -> %d, want 404", code)
	}
}

func TestTelemetryCSVNamesThePhone(t *testing.T) {
	h, st := newCatalogHandler(t)
	st.UpsertDevice("ip1", "iPhone", "iOS 17", "")
	st.SetDeviceDisplayName("ip1", "Máy 01")
	st.AddTelemetry(models.TelemetryLog{ID: "t1", DeviceID: "ip1", Action: "PLAY", Status: "OK"})
	st.AddTelemetry(models.TelemetryLog{ID: "t2", DeviceID: "gone", Action: "PLAY", Status: "OK"})

	rec := httptest.NewRecorder()
	h.ExportTelemetryCSV(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/telemetry/export.csv", nil))
	rows, err := csv.NewReader(rec.Body).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0][2] != "DeviceID" || rows[0][7] != "DeviceName" {
		t.Fatalf("header: %v (%d rows)", rows[0], len(rows))
	}
	byID := map[string][]string{}
	for _, r := range rows[1:] {
		byID[r[0]] = r
	}
	if byID["t1"][7] != "Máy 01" || byID["t2"][7] != "" {
		t.Fatalf("names: t1=%q t2=%q", byID["t1"][7], byID["t2"][7])
	}
}
