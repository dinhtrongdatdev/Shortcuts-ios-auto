package auth_test

import (
	"path/filepath"
	"testing"

	"music-orchestrator-be/internal/auth"
	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/store"
)

func TestAuthLifecycle(t *testing.T) {
	tmpFile := filepath.Join(t.TempDir(), "state.json")
	cfg := &config.Config{
		DefaultDeviceTok: "init-dev-token",
		DefaultAdminUser: "admin",
		DefaultAdminPass: "admin123",
		DataFile:         tmpFile,
		SessionTTLHours:  1,
	}

	st, err := store.New(cfg)
	if err != nil {
		t.Fatalf("store init failed: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mgr := auth.NewManager(st, 1)

	// 1. Default credentials should succeed
	sess, err := mgr.Login("admin", "admin123")
	if err != nil {
		t.Fatalf("expected valid login, got error: %v", err)
	}
	if _, ok := st.GetSession(sess.Token); !ok {
		t.Fatalf("expected session to exist in store")
	}

	// 2. Wrong password should fail
	if _, err := mgr.Login("admin", "wrongpass"); err == nil {
		t.Fatalf("expected login failure on wrong password")
	}

	// 3. Change password invalidates old session and creates new one
	newSess, err := mgr.ChangePassword("admin123", "newsecurepass99")
	if err != nil {
		t.Fatalf("change password failed: %v", err)
	}
	if _, ok := st.GetSession(sess.Token); ok {
		t.Fatalf("old session should be invalidated after password change")
	}
	if _, ok := st.GetSession(newSess.Token); !ok {
		t.Fatalf("new session should be active")
	}

	// 4. Old password fails, new password succeeds
	if _, err := mgr.Login("admin", "admin123"); err == nil {
		t.Fatalf("old password should no longer work")
	}
	if _, err := mgr.Login("admin", "newsecurepass99"); err != nil {
		t.Fatalf("new password should work: %v", err)
	}

	// 5. Rotate device token
	rotTok, err := mgr.RotateDeviceToken()
	if err != nil || rotTok == "init-dev-token" {
		t.Fatalf("expected rotated token, got %s (err=%v)", rotTok, err)
	}
}
