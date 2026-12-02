package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"noah/apps/user/data/schema"
	"noah/pkg/configkit"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
)

type memAccountStore struct {
	mu       sync.Mutex
	nextID   uint
	byID     map[uint]*schema.OAuthAccount
	byGitHub map[int64]*schema.OAuthAccount
}

func newMemAccountStore() *memAccountStore {
	return &memAccountStore{
		nextID:   1,
		byID:     map[uint]*schema.OAuthAccount{},
		byGitHub: map[int64]*schema.OAuthAccount{},
	}
}

func (m *memAccountStore) UpsertGitHubAccount(_ context.Context, input *schema.OAuthAccount) (*schema.OAuthAccount, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if existing, ok := m.byGitHub[input.GitHubID]; ok {
		existing.Username = input.Username
		existing.Name = input.Name
		if input.Email != "" {
			existing.Email = input.Email
		}
		existing.AvatarURL = input.AvatarURL
		cp := *existing
		return &cp, nil
	}

	acc := &schema.OAuthAccount{
		Model:     gorm.Model{ID: m.nextID},
		Provider:  "github",
		GitHubID:  input.GitHubID,
		Username:  input.Username,
		Name:      input.Name,
		Email:     input.Email,
		AvatarURL: input.AvatarURL,
	}
	m.nextID++
	m.byID[acc.ID] = acc
	m.byGitHub[acc.GitHubID] = acc
	cp := *acc
	return &cp, nil
}

func (m *memAccountStore) FindByID(_ context.Context, id uint) (*schema.OAuthAccount, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	acc, ok := m.byID[id]
	if !ok {
		return nil, gorm.ErrRecordNotFound
	}
	cp := *acc
	return &cp, nil
}

type memSessionStore struct {
	mu       sync.Mutex
	sessions map[string]*schema.UserSession
}

func newMemSessionStore() *memSessionStore {
	return &memSessionStore{
		sessions: map[string]*schema.UserSession{},
	}
}

func (m *memSessionStore) Create(_ context.Context, entity *schema.UserSession) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	cp := *entity
	m.sessions[entity.Session] = &cp
	return nil
}

func (m *memSessionStore) FindBySession(_ context.Context, sessionID string) (*schema.UserSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	rec, ok := m.sessions[sessionID]
	if !ok {
		return nil, gorm.ErrRecordNotFound
	}
	cp := *rec
	return &cp, nil
}

func (m *memSessionStore) Revoke(_ context.Context, sessionID string, revokedAt int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	rec, ok := m.sessions[sessionID]
	if !ok {
		return errors.New("not found")
	}
	t := revokedAt
	rec.RevokedAt = &t
	return nil
}

type handlerTransport struct {
	handler http.Handler
}

func (tr handlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	tr.handler.ServeHTTP(rec, req)
	resp := rec.Result()
	resp.Request = req
	return resp, nil
}

func newTestAuthRouter(t *testing.T, ghHandler http.Handler, cfg configkit.Auth, nowFn func() time.Time) (*chi.Mux, *memAccountStore, *memSessionStore) {
	t.Helper()
	accounts := newMemAccountStore()
	sessions := newMemSessionStore()

	h := NewAuthHandler(accounts, sessions)
	h.configProvider = func() configkit.Auth { return cfg }
	if ghHandler != nil {
		h.httpClient = &http.Client{Transport: handlerTransport{handler: ghHandler}}
	}
	if nowFn != nil {
		h.now = nowFn
	}

	mux := chi.NewMux()
	mux.Route("/api/v1/auth", func(r chi.Router) {
		r.Get("/github/login", h.GitHubLogin)
		r.Get("/github/callback", h.GitHubCallback)
		r.Get("/me", h.Me)
		r.Post("/logout", h.Logout)
	})
	return mux, accounts, sessions
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, c := range cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestGitHubOAuthFullFlowWithHiddenEmailAndLogout(t *testing.T) {
	fixedNow := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

	var gotCode, gotClientID, gotClientSecret, gotRedirectURI string
	var emailsEndpointCalled bool
	ghUsername := "octocat"

	ghHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			if err := r.ParseForm(); err != nil {
				t.Fatalf("parse form: %v", err)
			}
			gotCode = r.FormValue("code")
			gotClientID = r.FormValue("client_id")
			gotClientSecret = r.FormValue("client_secret")
			gotRedirectURI = r.FormValue("redirect_uri")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"access_token": "gho_test_access_token",
				"token_type":   "bearer",
				"scope":        "read:user,user:email",
			})
		case "/user":
			if r.Header.Get("Authorization") != "Bearer gho_test_access_token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":         10086,
				"login":      ghUsername,
				"name":       "The Octocat",
				"email":      "", // hidden email triggers /user/emails
				"avatar_url": "https://avatars.githubusercontent.com/u/10086",
			})
		case "/user/emails":
			emailsEndpointCalled = true
			if r.Header.Get("Authorization") != "Bearer gho_test_access_token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"email": "secondary@example.com", "primary": false, "verified": true},
				{"email": "octocat@airdb.com", "primary": true, "verified": true},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	cfg := configkit.Auth{
		GitHubClientID:     "client-id-123",
		GitHubClientSecret: "client-secret-456",
		GitHubRedirectURI:  "https://airdb.com/api/v1/auth/github/callback",
		FrontendBaseURL:    "https://airdb.com/noah-web",
		SessionSecret:      "super-secret-signing-key",
		SessionCookieName:  "noah_session",
		SessionTTLSeconds:  3600,
	}

	currentTime := fixedNow
	mux, accounts, _ := newTestAuthRouter(t, ghHandler, cfg, func() time.Time { return currentTime })

	// 1. GET /api/v1/auth/github/login
	loginReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/github/login", nil)
	loginRec := httptest.NewRecorder()
	mux.ServeHTTP(loginRec, loginReq)

	if loginRec.Code != http.StatusFound {
		t.Fatalf("login status = %d, want %d", loginRec.Code, http.StatusFound)
	}
	loc, err := url.Parse(loginRec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse login redirect: %v", err)
	}
	if !strings.HasSuffix(loc.Path, "/login/oauth/authorize") {
		t.Fatalf("unexpected authorize path: %s", loc.Path)
	}
	if loc.Query().Get("client_id") != cfg.GitHubClientID {
		t.Fatalf("client_id = %q", loc.Query().Get("client_id"))
	}
	if loc.Query().Get("redirect_uri") != cfg.GitHubRedirectURI {
		t.Fatalf("redirect_uri = %q", loc.Query().Get("redirect_uri"))
	}
	if loc.Query().Get("scope") != "read:user user:email" {
		t.Fatalf("scope = %q", loc.Query().Get("scope"))
	}
	state := loc.Query().Get("state")
	if state == "" {
		t.Fatalf("expected non-empty state")
	}

	stateCookie := findCookie(loginRec.Result().Cookies(), oauthStateCookieName)
	if stateCookie == nil {
		t.Fatalf("missing %s cookie", oauthStateCookieName)
	}
	if !stateCookie.HttpOnly || !stateCookie.Secure || stateCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected state cookie flags: HttpOnly=%v Secure=%v SameSite=%v", stateCookie.HttpOnly, stateCookie.Secure, stateCookie.SameSite)
	}

	// 2. GET /api/v1/auth/github/callback
	cbReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/github/callback?code=gh_code_xyz&state="+url.QueryEscape(state), nil)
	cbReq.AddCookie(stateCookie)
	cbRec := httptest.NewRecorder()
	mux.ServeHTTP(cbRec, cbReq)

	if cbRec.Code != http.StatusFound {
		t.Fatalf("callback status = %d, want %d", cbRec.Code, http.StatusFound)
	}
	if got := cbRec.Header().Get("Location"); got != "https://airdb.com/noah-web/console" {
		t.Fatalf("callback redirect = %q, want https://airdb.com/noah-web/console", got)
	}
	if gotCode != "gh_code_xyz" || gotClientID != cfg.GitHubClientID || gotClientSecret != cfg.GitHubClientSecret || gotRedirectURI != cfg.GitHubRedirectURI {
		t.Fatalf("unexpected token exchange params: code=%q client_id=%q redirect_uri=%q", gotCode, gotClientID, gotRedirectURI)
	}
	if !emailsEndpointCalled {
		t.Fatalf("expected /user/emails to be called when /user email is empty")
	}

	clearedState := findCookie(cbRec.Result().Cookies(), oauthStateCookieName)
	if clearedState == nil || clearedState.MaxAge != -1 {
		t.Fatalf("expected state cookie to be cleared, got %+v", clearedState)
	}

	sessionCookie := findCookie(cbRec.Result().Cookies(), "noah_session")
	if sessionCookie == nil || sessionCookie.Value == "" {
		t.Fatalf("expected noah_session cookie to be set")
	}
	if !sessionCookie.HttpOnly || !sessionCookie.Secure || sessionCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected session cookie flags: %+v", sessionCookie)
	}

	// Verify DB account persisted
	if len(accounts.byGitHub) != 1 {
		t.Fatalf("stored accounts = %d, want 1", len(accounts.byGitHub))
	}

	// 3. GET /api/v1/auth/me (with cookie)
	meReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	meReq.AddCookie(sessionCookie)
	meRec := httptest.NewRecorder()
	mux.ServeHTTP(meRec, meReq)

	if meRec.Code != http.StatusOK {
		t.Fatalf("/me status = %d, want %d, body=%s", meRec.Code, http.StatusOK, meRec.Body.String())
	}
	var userResp authUserResponse
	if err := json.NewDecoder(meRec.Body).Decode(&userResp); err != nil {
		t.Fatalf("decode /me: %v", err)
	}
	if userResp.GitHubID != 10086 || userResp.Username != "octocat" || userResp.Email != "octocat@airdb.com" || userResp.AvatarURL != "https://avatars.githubusercontent.com/u/10086" {
		t.Fatalf("unexpected /me user: %+v", userResp)
	}

	// 3b. GET /api/v1/auth/me (with Authorization: Bearer fallback)
	bearerReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	bearerReq.Header.Set("Authorization", "Bearer "+sessionCookie.Value)
	bearerRec := httptest.NewRecorder()
	mux.ServeHTTP(bearerRec, bearerReq)
	if bearerRec.Code != http.StatusOK {
		t.Fatalf("/me bearer status = %d, want %d", bearerRec.Code, http.StatusOK)
	}

	// 4. POST /api/v1/auth/logout
	logoutReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	logoutReq.AddCookie(sessionCookie)
	logoutRec := httptest.NewRecorder()
	mux.ServeHTTP(logoutRec, logoutReq)

	if logoutRec.Code != http.StatusOK {
		t.Fatalf("/logout status = %d, want %d", logoutRec.Code, http.StatusOK)
	}
	clearedSession := findCookie(logoutRec.Result().Cookies(), "noah_session")
	if clearedSession == nil || clearedSession.MaxAge != -1 {
		t.Fatalf("expected noah_session cookie to be cleared, got %+v", clearedSession)
	}

	// 5. Reusing revoked session cookie on /api/v1/auth/me must return 401
	revokedReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	revokedReq.AddCookie(sessionCookie)
	revokedRec := httptest.NewRecorder()
	mux.ServeHTTP(revokedRec, revokedReq)

	if revokedRec.Code != http.StatusUnauthorized {
		t.Fatalf("/me after logout status = %d, want %d", revokedRec.Code, http.StatusUnauthorized)
	}

	// 6. Returning user with updated username updates existing account rather than duplicating
	ghUsername = "octocat-renamed"
	loginReq2 := httptest.NewRequest(http.MethodGet, "/api/v1/auth/github/login", nil)
	loginRec2 := httptest.NewRecorder()
	mux.ServeHTTP(loginRec2, loginReq2)
	loc2, _ := url.Parse(loginRec2.Header().Get("Location"))
	state2 := loc2.Query().Get("state")
	stateCookie2 := findCookie(loginRec2.Result().Cookies(), oauthStateCookieName)

	cbReq2 := httptest.NewRequest(http.MethodGet, "/api/v1/auth/github/callback?code=gh_code_2&state="+url.QueryEscape(state2), nil)
	cbReq2.AddCookie(stateCookie2)
	cbRec2 := httptest.NewRecorder()
	mux.ServeHTTP(cbRec2, cbReq2)

	if cbRec2.Code != http.StatusFound || cbRec2.Header().Get("Location") != "https://airdb.com/noah-web/console" {
		t.Fatalf("second callback failed: code=%d loc=%q", cbRec2.Code, cbRec2.Header().Get("Location"))
	}
	if len(accounts.byGitHub) != 1 {
		t.Fatalf("expected 1 account after re-login, got %d", len(accounts.byGitHub))
	}
	if accounts.byGitHub[10086].Username != "octocat-renamed" {
		t.Fatalf("updated username = %q, want octocat-renamed", accounts.byGitHub[10086].Username)
	}
}

func TestGitHubCallbackErrorRedirects(t *testing.T) {
	fixedNow := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

	ghHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			_ = r.ParseForm()
			if r.FormValue("code") == "bad_code" {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]string{
					"error":             "bad_verification_code",
					"error_description": "The code passed is incorrect or expired.",
				})
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "tok"})
		case "/user":
			w.WriteHeader(http.StatusInternalServerError)
		}
	})

	cfg := configkit.Auth{
		GitHubClientID:     "cid",
		GitHubClientSecret: "csec",
		GitHubRedirectURI:  "https://airdb.com/api/v1/auth/github/callback",
		FrontendBaseURL:    "https://airdb.com/noah-web",
		SessionSecret:      "secret-key",
	}

	mux, _, _ := newTestAuthRouter(t, ghHandler, cfg, func() time.Time { return fixedNow })

	validState := "valid-state-nonce"
	validCookie := &http.Cookie{
		Name:  oauthStateCookieName,
		Value: signOAuthStateCookie(cfg.SessionSecret, validState, fixedNow.Add(5*time.Minute).Unix(), ""),
	}
	expiredCookie := &http.Cookie{
		Name:  oauthStateCookieName,
		Value: signOAuthStateCookie(cfg.SessionSecret, validState, fixedNow.Add(-1*time.Minute).Unix(), ""),
	}

	tests := []struct {
		name         string
		query        string
		cookie       *http.Cookie
		wantErrParam string
	}{
		{
			name:         "github access_denied",
			query:        "error=access_denied",
			wantErrParam: "access_denied",
		},
		{
			name:         "missing state cookie",
			query:        "code=abc&state=" + validState,
			wantErrParam: "invalid_state",
		},
		{
			name:         "mismatched state",
			query:        "code=abc&state=wrong-state",
			cookie:       validCookie,
			wantErrParam: "invalid_state",
		},
		{
			name:         "expired state cookie",
			query:        "code=abc&state=" + validState,
			cookie:       expiredCookie,
			wantErrParam: "invalid_state",
		},
		{
			name:         "missing code",
			query:        "state=" + validState,
			cookie:       validCookie,
			wantErrParam: "missing_code",
		},
		{
			name:         "token exchange error",
			query:        "code=bad_code&state=" + validState,
			cookie:       validCookie,
			wantErrParam: "token_exchange_failed",
		},
		{
			name:         "github user api error",
			query:        "code=good_code&state=" + validState,
			cookie:       validCookie,
			wantErrParam: "github_user_fetch_failed",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/github/callback?"+tc.query, nil)
			if tc.cookie != nil {
				req.AddCookie(tc.cookie)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			if rec.Code != http.StatusFound {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
			}
			want := "https://airdb.com/noah-web/login?error=" + tc.wantErrParam
			if got := rec.Header().Get("Location"); got != want {
				t.Fatalf("Location = %q, want %q", got, want)
			}
		})
	}
}

func TestMeUnauthorizedCases(t *testing.T) {
	fixedNow := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	cfg := configkit.Auth{
		SessionSecret:     "secret-key",
		SessionCookieName: "noah_session",
	}
	mux, _, _ := newTestAuthRouter(t, nil, cfg, func() time.Time { return fixedNow })

	// No cookie
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no cookie status = %d, want 401", rec.Code)
	}

	// Wrong secret signed token
	wrongToken, err := signSessionJWT("different-secret", sessionClaims{
		JTI: "sess1", Sub: "1", Iat: fixedNow.Unix(), Exp: fixedNow.Add(time.Hour).Unix(),
	})
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req.AddCookie(&http.Cookie{Name: "noah_session", Value: wrongToken})
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong secret status = %d, want 401", rec.Code)
	}

	// Expired token
	expiredToken, err := signSessionJWT(cfg.SessionSecret, sessionClaims{
		JTI: "sess1", Sub: "1", Iat: fixedNow.Add(-2 * time.Hour).Unix(), Exp: fixedNow.Add(-time.Hour).Unix(),
	})
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req.AddCookie(&http.Cookie{Name: "noah_session", Value: expiredToken})
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expired token status = %d, want 401", rec.Code)
	}
}

func TestGitHubOAuthCustomRedirectWithTokenFragment(t *testing.T) {
	fixedNow := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

	ghHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "tok"})
		case "/user":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":         42,
				"login":      "dean",
				"name":       "Dean",
				"email":      "dean@airdb.com",
				"avatar_url": "https://avatars.githubusercontent.com/u/42",
			})
		}
	})

	cfg := configkit.Auth{
		GitHubClientID:     "cid",
		GitHubClientSecret: "csec",
		GitHubRedirectURI:  "https://aid.run/api/v1/auth/github/callback",
		FrontendBaseURL:    "https://airdb.com/noah-web",
		SessionSecret:      "secret-key",
	}
	mux, _, _ := newTestAuthRouter(t, ghHandler, cfg, func() time.Time { return fixedNow })

	// Allowed localhost redirect returns #token=<jwt> so AuthCallback.tsx can store Bearer token cross-site.
	redirectParam := "http://localhost:4321/noah-web/auth/callback"
	loginReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/github/login?redirect="+url.QueryEscape(redirectParam), nil)
	loginRec := httptest.NewRecorder()
	mux.ServeHTTP(loginRec, loginReq)

	loc, _ := url.Parse(loginRec.Header().Get("Location"))
	state := loc.Query().Get("state")
	stateCookie := findCookie(loginRec.Result().Cookies(), oauthStateCookieName)

	cbReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/github/callback?code=ok&state="+url.QueryEscape(state), nil)
	cbReq.AddCookie(stateCookie)
	cbRec := httptest.NewRecorder()
	mux.ServeHTTP(cbRec, cbReq)

	if cbRec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", cbRec.Code)
	}
	cbLoc, err := url.Parse(cbRec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse redirect: %v", err)
	}
	if cbLoc.Scheme+"://"+cbLoc.Host+cbLoc.Path != redirectParam {
		t.Fatalf("redirect target = %q, want %q", cbLoc.String(), redirectParam)
	}
	fragValues, _ := url.ParseQuery(cbLoc.Fragment)
	token := fragValues.Get("token")
	if token == "" {
		t.Fatalf("expected #token=... fragment in %q", cbLoc.String())
	}

	// Token from fragment works on /api/v1/auth/me via Bearer header.
	meReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	meReq.Header.Set("Authorization", "Bearer "+token)
	meRec := httptest.NewRecorder()
	mux.ServeHTTP(meRec, meReq)
	if meRec.Code != http.StatusOK {
		t.Fatalf("/me status = %d, want 200", meRec.Code)
	}

	// Untrusted redirect origin is ignored and falls back to FRONTEND_BASE_URL/console.
	evilReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/github/login?redirect="+url.QueryEscape("https://evil.example/steal"), nil)
	evilRec := httptest.NewRecorder()
	mux.ServeHTTP(evilRec, evilReq)
	evilLoc, _ := url.Parse(evilRec.Header().Get("Location"))
	evilState := evilLoc.Query().Get("state")
	evilCookie := findCookie(evilRec.Result().Cookies(), oauthStateCookieName)

	evilCB := httptest.NewRequest(http.MethodGet, "/api/v1/auth/github/callback?code=ok&state="+url.QueryEscape(evilState), nil)
	evilCB.AddCookie(evilCookie)
	evilCBRec := httptest.NewRecorder()
	mux.ServeHTTP(evilCBRec, evilCB)
	if got := evilCBRec.Header().Get("Location"); got != "https://airdb.com/noah-web/console" {
		t.Fatalf("evil redirect Location = %q, want default console URL", got)
	}
}
