package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/chenbin3625/OpenSync-fnOS/internal/store"
)

const (
	standaloneSessionCookieName = "opensync_session"
	standaloneSessionTTL        = 7 * 24 * time.Hour
	standaloneMinPasswordLen    = 8
)

type standaloneSessionClaims struct {
	Username string `json:"u"`
	Epoch    int64  `json:"e"`
	Exp      int64  `json:"exp"`
}

// SetStandaloneMode enables or disables standalone/Docker password-based session authentication.
func (s *Server) SetStandaloneMode(enabled bool) {
	s.standaloneMode = enabled
}

func (s *Server) signStandaloneSession(claims standaloneSessionClaims) (string, error) {
	if s.cipher == nil {
		return "", errors.New("session cipher unavailable")
	}
	key := s.cipher.SessionKey()
	if len(key) == 0 {
		return "", errors.New("session signing key unavailable")
	}
	defer clear(key)

	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	encodedPayload := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(encodedPayload))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return encodedPayload + "." + sig, nil
}

func (s *Server) parseStandaloneSession(token string) (standaloneSessionClaims, bool) {
	var claims standaloneSessionClaims
	if s.cipher == nil || token == "" {
		return claims, false
	}
	dot := strings.IndexByte(token, '.')
	if dot <= 0 || dot >= len(token)-1 {
		return claims, false
	}
	encodedPayload := token[:dot]
	encodedSig := token[dot+1:]

	key := s.cipher.SessionKey()
	if len(key) == 0 {
		return claims, false
	}
	defer clear(key)

	expectedMAC := hmac.New(sha256.New, key)
	_, _ = expectedMAC.Write([]byte(encodedPayload))
	expectedSig := expectedMAC.Sum(nil)

	gotSig, err := base64.RawURLEncoding.DecodeString(encodedSig)
	if err != nil || !hmac.Equal(gotSig, expectedSig) {
		return claims, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(encodedPayload)
	if err != nil {
		return claims, false
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return claims, false
	}
	if claims.Username == "" || claims.Exp <= time.Now().Unix() {
		return claims, false
	}
	return claims, true
}

func (s *Server) authenticateStandaloneRequest(r *http.Request) (store.StandaloneAuthConfig, bool, error) {
	cfg, err := s.store.GetStandaloneAuth(r.Context())
	if err != nil {
		return cfg, false, err
	}
	if !cfg.Configured() {
		return cfg, false, nil
	}
	cookie, err := r.Cookie(standaloneSessionCookieName)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		return cfg, false, nil
	}
	claims, ok := s.parseStandaloneSession(cookie.Value)
	if !ok {
		return cfg, false, nil
	}
	if claims.Username != cfg.Username || claims.Epoch != cfg.SessionEpoch {
		return cfg, false, nil
	}
	return cfg, true, nil
}

func isSecureRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	for _, raw := range r.Header.Values("X-Forwarded-Proto") {
		for _, part := range strings.Split(raw, ",") {
			if strings.EqualFold(strings.TrimSpace(part), "https") {
				return true
			}
		}
	}
	return false
}

func (s *Server) setStandaloneSessionCookie(w http.ResponseWriter, r *http.Request, cfg store.StandaloneAuthConfig) error {
	exp := time.Now().Add(standaloneSessionTTL)
	token, err := s.signStandaloneSession(standaloneSessionClaims{
		Username: cfg.Username,
		Epoch:    cfg.SessionEpoch,
		Exp:      exp.Unix(),
	})
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     standaloneSessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isSecureRequest(r),
		MaxAge:   int(standaloneSessionTTL / time.Second),
		Expires:  exp,
	})
	return nil
}

func clearStandaloneSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     standaloneSessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isSecureRequest(r),
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
	})
}

// standaloneAuthMiddleware enforces session cookie authentication on /api/ routes
// while allowing the embedded SPA static assets to load so the login UI can render.
func (s *Server) standaloneAuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		// WebSocket upgrade uses a single-use ticket issued by POST /api/v1/ws/ticket,
		// which is already protected by this middleware.
		if r.URL.Path == "/api/v1/ws" {
			next.ServeHTTP(w, r)
			return
		}
		_, ok, err := s.authenticateStandaloneRequest(r)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "AUTH_ERROR", "鉴权状态读取失败")
			return
		}
		if !ok {
			writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "请先登录后再访问")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) verifyStandalonePassword(ctx context.Context, _ string, password string) error {
	cfg, err := s.store.GetStandaloneAuth(ctx)
	if err != nil {
		return err
	}
	if !cfg.Configured() {
		return errAdminPasswordUnavailable
	}
	if !store.VerifyStandalonePassword(password, cfg.PasswordHash) {
		return errAdminPasswordInvalid
	}
	return nil
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.standaloneMode {
		writeData(w, http.StatusOK, map[string]any{
			"standalone":    false,
			"authenticated": true,
			"needs_setup":   false,
			"username":      "",
		})
		return
	}
	cfg, authenticated, err := s.authenticateStandaloneRequest(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "AUTH_ERROR", err.Error())
		return
	}
	username := ""
	if authenticated {
		username = cfg.Username
	}
	writeData(w, http.StatusOK, map[string]any{
		"standalone":    true,
		"authenticated": authenticated,
		"needs_setup":   !cfg.Configured(),
		"username":      username,
	})
}

func (s *Server) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.standaloneMode {
		writeError(w, http.StatusNotFound, "NOT_STANDALONE", "当前未启用独立鉴权模式")
		return
	}
	current, err := s.store.GetStandaloneAuth(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "AUTH_ERROR", err.Error())
		return
	}
	if current.Configured() {
		writeError(w, http.StatusConflict, "ALREADY_CONFIGURED", "管理员密码已初始化，请直接登录")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, 16<<10, &req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	username := strings.TrimSpace(req.Username)
	if username == "" {
		username = "admin"
	}
	if !systemUsernameRegexp.MatchString(username) {
		writeError(w, http.StatusBadRequest, "INVALID_USERNAME", "用户名只能包含字母、数字、点、下划线或短横线")
		return
	}
	if len([]rune(req.Password)) < standaloneMinPasswordLen {
		writeError(w, http.StatusBadRequest, "PASSWORD_TOO_SHORT", "管理员密码至少需要 8 位字符")
		return
	}
	if len(req.Password) > adminPasswordMaxBytes {
		writeError(w, http.StatusBadRequest, "PASSWORD_TOO_LONG", "管理员密码长度过长")
		return
	}
	hash, err := store.HashStandalonePassword(req.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "AUTH_SETUP_FAILED", err.Error())
		return
	}
	cfg := store.StandaloneAuthConfig{
		Username:     username,
		PasswordHash: hash,
		SessionEpoch: 1,
	}
	if err := s.store.SaveStandaloneAuth(r.Context(), cfg); err != nil {
		writeError(w, http.StatusInternalServerError, "AUTH_SETUP_FAILED", err.Error())
		return
	}
	if err := s.setStandaloneSessionCookie(w, r, cfg); err != nil {
		writeError(w, http.StatusInternalServerError, "SESSION_SIGN_FAILED", err.Error())
		return
	}
	writeData(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"username":      cfg.Username,
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.standaloneMode {
		writeError(w, http.StatusNotFound, "NOT_STANDALONE", "当前未启用独立鉴权模式")
		return
	}
	cfg, err := s.store.GetStandaloneAuth(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "AUTH_ERROR", err.Error())
		return
	}
	if !cfg.Configured() {
		writeError(w, http.StatusPreconditionRequired, "AUTH_SETUP_REQUIRED", "请先初始化管理员密码")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, 16<<10, &req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	if req.Password == "" {
		writeError(w, http.StatusBadRequest, "PASSWORD_REQUIRED", "请输入管理员密码")
		return
	}
	if len(req.Password) > adminPasswordMaxBytes {
		writeError(w, http.StatusForbidden, "INVALID_CREDENTIALS", "用户名或密码错误")
		return
	}

	guard := &s.adminPasswordGuard
	if !guard.mu.TryLock() {
		writeError(w, http.StatusTooManyRequests, "AUTH_BUSY", "正在验证登录信息，请稍后重试")
		return
	}
	defer guard.mu.Unlock()
	if wait := guard.lockedFor(time.Now()); wait > 0 {
		writeError(w, http.StatusTooManyRequests, "AUTH_LOCKED",
			"密码错误次数过多，请稍后重试")
		return
	}

	username := strings.TrimSpace(req.Username)
	if username == "" {
		username = cfg.Username
	}
	ok := username == cfg.Username && store.VerifyStandalonePassword(req.Password, cfg.PasswordHash)
	if !ok {
		guard.record(time.Now(), false)
		writeError(w, http.StatusForbidden, "INVALID_CREDENTIALS", "用户名或密码错误")
		return
	}
	guard.record(time.Now(), true)

	if err := s.setStandaloneSessionCookie(w, r, cfg); err != nil {
		writeError(w, http.StatusInternalServerError, "SESSION_SIGN_FAILED", err.Error())
		return
	}
	writeData(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"username":      cfg.Username,
	})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	clearStandaloneSessionCookie(w, r)
	writeData(w, http.StatusOK, map[string]bool{"logged_out": true})
}

func (s *Server) handleAuthChangePassword(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.standaloneMode {
		writeError(w, http.StatusNotFound, "NOT_STANDALONE", "当前未启用独立鉴权模式")
		return
	}
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(w, r, 16<<10, &req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	if len([]rune(req.NewPassword)) < standaloneMinPasswordLen {
		writeError(w, http.StatusBadRequest, "PASSWORD_TOO_SHORT", "新密码至少需要 8 位字符")
		return
	}
	if len(req.NewPassword) > adminPasswordMaxBytes {
		writeError(w, http.StatusBadRequest, "PASSWORD_TOO_LONG", "新密码长度过长")
		return
	}
	if !s.confirmAdminPassword(w, r, req.CurrentPassword) {
		return
	}
	cfg, err := s.store.GetStandaloneAuth(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "AUTH_ERROR", err.Error())
		return
	}
	hash, err := store.HashStandalonePassword(req.NewPassword)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "AUTH_UPDATE_FAILED", err.Error())
		return
	}
	cfg.PasswordHash = hash
	cfg.SessionEpoch++
	if err := s.store.SaveStandaloneAuth(r.Context(), cfg); err != nil {
		writeError(w, http.StatusInternalServerError, "AUTH_UPDATE_FAILED", err.Error())
		return
	}
	if err := s.setStandaloneSessionCookie(w, r, cfg); err != nil {
		writeError(w, http.StatusInternalServerError, "SESSION_SIGN_FAILED", err.Error())
		return
	}
	writeData(w, http.StatusOK, map[string]bool{"updated": true})
}
