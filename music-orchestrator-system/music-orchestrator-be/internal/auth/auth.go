package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
)

const SessionCookieName = "mo_admin_session"

type loginAttempt struct {
	count   int
	resetAt time.Time
}

type Manager struct {
	store      *store.Store
	ttl        time.Duration
	mu         sync.Mutex
	attempts   map[string]*loginAttempt
}

func NewManager(st *store.Store, ttlHours int) *Manager {
	if ttlHours <= 0 {
		ttlHours = 24
	}
	return &Manager{
		store:    st,
		ttl:      time.Duration(ttlHours) * time.Hour,
		attempts: make(map[string]*loginAttempt),
	}
}

func generateRandomHex(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		return strings.TrimSpace(parts[0])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (m *Manager) CheckRateLimit(r *http.Request) bool {
	ip := clientIP(r)
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now()
	att, exists := m.attempts[ip]
	if !exists || now.After(att.resetAt) {
		m.attempts[ip] = &loginAttempt{count: 1, resetAt: now.Add(1 * time.Minute)}
		return true
	}
	att.count++
	return att.count <= 5
}

func (m *Manager) ResetRateLimit(r *http.Request) {
	ip := clientIP(r)
	m.mu.Lock()
	delete(m.attempts, ip)
	m.mu.Unlock()
}

func (m *Manager) Login(username, password string) (models.Session, error) {
	admin := m.store.GetAdmin()
	if subtle.ConstantTimeCompare([]byte(username), []byte(admin.Username)) != 1 {
		return models.Session{}, fmt.Errorf("invalid credentials")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(admin.PasswordHash), []byte(password)); err != nil {
		return models.Session{}, fmt.Errorf("invalid credentials")
	}
	tok, err := generateRandomHex(32)
	if err != nil {
		return models.Session{}, err
	}
	sess := models.Session{
		Token:     tok,
		Username:  admin.Username,
		ExpiresAt: time.Now().Add(m.ttl),
	}
	if err := m.store.CreateSession(sess); err != nil {
		return models.Session{}, err
	}
	return sess, nil
}

func (m *Manager) ChangePassword(oldPass, newPass string) (models.Session, error) {
	if len(newPass) < 8 {
		return models.Session{}, fmt.Errorf("mật khẩu mới phải có ít nhất 8 ký tự")
	}
	admin := m.store.GetAdmin()
	if err := bcrypt.CompareHashAndPassword([]byte(admin.PasswordHash), []byte(oldPass)); err != nil {
		return models.Session{}, fmt.Errorf("mật khẩu hiện tại không chính xác")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(newPass), bcrypt.DefaultCost)
	if err != nil {
		return models.Session{}, err
	}
	if err := m.store.UpdateAdminPassword(string(hash)); err != nil {
		return models.Session{}, err
	}
	// Issue a fresh session so current admin stays logged in
	tok, err := generateRandomHex(32)
	if err != nil {
		return models.Session{}, err
	}
	sess := models.Session{
		Token:     tok,
		Username:  admin.Username,
		ExpiresAt: time.Now().Add(m.ttl),
	}
	_ = m.store.CreateSession(sess)
	return sess, nil
}

func (m *Manager) RotateDeviceToken() (string, error) {
	tok, err := generateRandomHex(24)
	if err != nil {
		return "", err
	}
	newToken := "mo_dev_" + tok
	m.store.UpdateSettings(func(st *models.SystemSettings) {
		st.DeviceAPIToken = newToken
	})
	return newToken, nil
}

func (m *Manager) SetSessionCookie(w http.ResponseWriter, r *http.Request, sess models.Session) {
	isSecure := r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    sess.Token,
		Path:     "/",
		Expires:  sess.ExpiresAt,
		HttpOnly: true,
		Secure:   isSecure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (m *Manager) ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

func (m *Manager) IsAuthenticated(r *http.Request) bool {
	c, err := r.Cookie(SessionCookieName)
	if err != nil || c.Value == "" {
		return false
	}
	_, ok := m.store.GetSession(c.Value)
	return ok
}

func (m *Manager) RequireAdminPage(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !m.IsAuthenticated(r) {
			http.Redirect(w, r, "/admin/login", http.StatusFound)
			return
		}
		next(w, r)
	}
}

func (m *Manager) RequireAdminAPI(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !m.IsAuthenticated(r) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized admin session"}`))
			return
		}
		next(w, r)
	}
}

func (m *Manager) RequireDeviceAPI(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		expected := m.store.GetSettings().DeviceAPIToken
		authHeader := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		queryToken := r.URL.Query().Get("token")

		validHeader := subtle.ConstantTimeCompare([]byte(authHeader), []byte(expected)) == 1
		validQuery := subtle.ConstantTimeCompare([]byte(queryToken), []byte(expected)) == 1

		if !validHeader && !validQuery {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid device api token"}`))
			return
		}
		next(w, r)
	}
}
