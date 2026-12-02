package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"noah/apps/user/data/schema"
	"noah/pkg/configkit"
)

const (
	oauthStateCookieName = "noah_oauth_state"
	oauthStateTTL        = 10 * time.Minute
	githubOAuthScope     = "read:user user:email"
	defaultGitHubBaseURL = "https://github.com"
	defaultGitHubAPIBase = "https://api.github.com"
	githubUserAgent      = "noah-auth"
)

type oauthAccountStore interface {
	UpsertGitHubAccount(ctx context.Context, input *schema.OAuthAccount) (*schema.OAuthAccount, error)
	FindByID(ctx context.Context, id uint) (*schema.OAuthAccount, error)
}

type userSessionStore interface {
	Create(ctx context.Context, entity *schema.UserSession) error
	FindBySession(ctx context.Context, sessionID string) (*schema.UserSession, error)
	Revoke(ctx context.Context, sessionID string, revokedAt int64) error
}

type AuthHandler struct {
	accounts       oauthAccountStore
	sessions       userSessionStore
	configProvider func() configkit.Auth
	httpClient     *http.Client
	githubBaseURL  string
	githubAPIBase  string
	now            func() time.Time
}

func NewAuthHandler(accounts oauthAccountStore, sessions userSessionStore) *AuthHandler {
	return &AuthHandler{
		accounts:       accounts,
		sessions:       sessions,
		configProvider: configkit.ResolveAuthConfig,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
		},
		githubBaseURL: defaultGitHubBaseURL,
		githubAPIBase: defaultGitHubAPIBase,
		now:           time.Now,
	}
}

type authUserResponse struct {
	ID        uint   `json:"id"`
	GitHubID  int64  `json:"github_id"`
	Username  string `json:"username"`
	Name      string `json:"name,omitempty"`
	Email     string `json:"email"`
	AvatarURL string `json:"avatar_url"`
}

type githubTokenResponse struct {
	AccessToken      string `json:"access_token"`
	TokenType        string `json:"token_type"`
	Scope            string `json:"scope"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

type githubUserProfile struct {
	ID        int64  `json:"id"`
	Login     string `json:"login"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	AvatarURL string `json:"avatar_url"`
}

type githubUserEmail struct {
	Email      string `json:"email"`
	Primary    bool   `json:"primary"`
	Verified   bool   `json:"verified"`
	Visibility string `json:"visibility"`
}

// GitHubLogin handles GET /api/v1/auth/github/login.
// It generates a random state, stores it in a short-lived HttpOnly cookie,
// and redirects to GitHub's OAuth authorize endpoint.
func (h *AuthHandler) GitHubLogin(w http.ResponseWriter, r *http.Request) {
	cfg := h.configProvider()
	if cfg.GitHubClientID == "" || cfg.GitHubRedirectURI == "" || cfg.SessionSecret == "" {
		writeJSON(w, http.StatusInternalServerError, map[string]string{
			"error": "github oauth is not configured",
		})
		return
	}

	state, err := randomToken(32)
	if err != nil {
		log.Printf("auth: failed to generate oauth state: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{
			"error": "failed to initialize login",
		})
		return
	}

	now := h.now().UTC()
	exp := now.Add(oauthStateTTL)
	redirectTarget := validateFrontendRedirect(cfg, r.URL.Query().Get("redirect"))
	cookieVal := signOAuthStateCookie(cfg.SessionSecret, state, exp.Unix(), redirectTarget)

	http.SetCookie(w, &http.Cookie{
		Name:     oauthStateCookieName,
		Value:    cookieVal,
		Path:     "/",
		Domain:   cfg.CookieDomain,
		Expires:  exp,
		MaxAge:   int(oauthStateTTL.Seconds()),
		HttpOnly: true,
		Secure:   isSecureCookie(cfg, r),
		SameSite: http.SameSiteLaxMode,
	})

	params := url.Values{}
	params.Set("client_id", cfg.GitHubClientID)
	params.Set("redirect_uri", cfg.GitHubRedirectURI)
	params.Set("scope", githubOAuthScope)
	params.Set("state", state)

	authorizeURL := strings.TrimRight(h.githubBaseURL, "/") + "/login/oauth/authorize?" + params.Encode()
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, authorizeURL, http.StatusFound)
}

// GitHubCallback handles GET /api/v1/auth/github/callback.
// It validates state, exchanges code for access_token, fetches GitHub user info
// (and /user/emails for hidden emails), upserts the account, issues a signed session,
// and redirects back to the frontend console or login error page.
func (h *AuthHandler) GitHubCallback(w http.ResponseWriter, r *http.Request) {
	cfg := h.configProvider()
	secure := isSecureCookie(cfg, r)

	// Always clear the one-time OAuth state cookie.
	clearCookie(w, oauthStateCookieName, cfg.CookieDomain, secure)

	now := h.now().UTC()
	var statePayload *oauthStatePayload
	var stateValid bool
	if stateCookie, err := r.Cookie(oauthStateCookieName); err == nil {
		if parsed, ok := parseOAuthStateCookie(cfg.SessionSecret, stateCookie.Value, now); ok {
			statePayload = parsed
		}
	}

	redirectTarget := ""
	if statePayload != nil {
		redirectTarget = validateFrontendRedirect(cfg, statePayload.Redirect)
	}

	query := r.URL.Query()
	if oauthErr := strings.TrimSpace(query.Get("error")); oauthErr != "" {
		h.redirectLoginError(w, r, cfg, redirectTarget, sanitizeErrorCode(oauthErr))
		return
	}

	if cfg.GitHubClientID == "" || cfg.GitHubClientSecret == "" || cfg.GitHubRedirectURI == "" || cfg.SessionSecret == "" {
		h.redirectLoginError(w, r, cfg, redirectTarget, "oauth_not_configured")
		return
	}

	state := query.Get("state")
	if stateCookie, err := r.Cookie(oauthStateCookieName); err == nil {
		_, stateValid = verifyOAuthStateCookie(cfg.SessionSecret, stateCookie.Value, state, now)
	}
	if !stateValid {
		h.redirectLoginError(w, r, cfg, redirectTarget, "invalid_state")
		return
	}

	code := strings.TrimSpace(query.Get("code"))
	if code == "" {
		h.redirectLoginError(w, r, cfg, redirectTarget, "missing_code")
		return
	}

	accessToken, err := h.exchangeGitHubCode(r.Context(), cfg, code)
	if err != nil {
		log.Printf("auth: github token exchange failed: %v", err)
		h.redirectLoginError(w, r, cfg, redirectTarget, "token_exchange_failed")
		return
	}

	ghUser, err := h.fetchGitHubUser(r.Context(), accessToken)
	if err != nil {
		log.Printf("auth: github user fetch failed: %v", err)
		h.redirectLoginError(w, r, cfg, redirectTarget, "github_user_fetch_failed")
		return
	}

	email := strings.TrimSpace(ghUser.Email)
	if email == "" {
		resolvedEmail, emailErr := h.fetchGitHubPrimaryEmail(r.Context(), accessToken)
		if emailErr != nil {
			log.Printf("auth: github user emails fetch warning: %v", emailErr)
		} else {
			email = resolvedEmail
		}
	}

	if h.accounts == nil || h.sessions == nil {
		log.Printf("auth: account or session repository is not initialized")
		h.redirectLoginError(w, r, cfg, redirectTarget, "server_error")
		return
	}

	account, err := h.accounts.UpsertGitHubAccount(r.Context(), &schema.OAuthAccount{
		Provider:  "github",
		GitHubID:  ghUser.ID,
		Username:  ghUser.Login,
		Name:      ghUser.Name,
		Email:     email,
		AvatarURL: ghUser.AvatarURL,
	})
	if err != nil {
		log.Printf("auth: upsert github account failed: %v", err)
		h.redirectLoginError(w, r, cfg, redirectTarget, "user_persist_failed")
		return
	}

	sessionID, err := randomToken(32)
	if err != nil {
		log.Printf("auth: failed to generate session id: %v", err)
		h.redirectLoginError(w, r, cfg, redirectTarget, "session_create_failed")
		return
	}

	ttl := time.Duration(cfg.SessionTTLSeconds) * time.Second
	if ttl <= 0 {
		ttl = time.Duration(configkit.DefaultSessionTTLSeconds) * time.Second
	}
	exp := now.Add(ttl)

	sessionRecord := &schema.UserSession{
		Session:    sessionID,
		UserID:     account.ID,
		GitHubID:   account.GitHubID,
		Encryption: "HS256",
		IssuedAt:   now.Unix(),
		ExpiredAt:  exp.Unix(),
	}
	if err := h.sessions.Create(r.Context(), sessionRecord); err != nil {
		log.Printf("auth: persist session failed: %v", err)
		h.redirectLoginError(w, r, cfg, redirectTarget, "session_create_failed")
		return
	}

	signedToken, err := signSessionJWT(cfg.SessionSecret, sessionClaims{
		JTI:      sessionID,
		Sub:      strconv.FormatUint(uint64(account.ID), 10),
		GitHubID: account.GitHubID,
		Username: account.Username,
		Iat:      now.Unix(),
		Exp:      exp.Unix(),
	})
	if err != nil {
		log.Printf("auth: sign session token failed: %v", err)
		h.redirectLoginError(w, r, cfg, redirectTarget, "session_create_failed")
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName(cfg),
		Value:    signedToken,
		Path:     "/",
		Domain:   cfg.CookieDomain,
		Expires:  exp,
		MaxAge:   int(ttl.Seconds()),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})

	successTarget := frontendBaseURL(cfg) + "/console"
	if redirectTarget != "" {
		successTarget = appendTokenFragment(redirectTarget, signedToken)
	}

	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, successTarget, http.StatusFound)
}

// Me handles GET /api/v1/auth/me.
// It validates the current session and returns basic info for the logged-in user (401 if unauthenticated).
func (h *AuthHandler) Me(w http.ResponseWriter, r *http.Request) {
	cfg := h.configProvider()
	token := extractSessionToken(r, sessionCookieName(cfg))
	if token == "" || cfg.SessionSecret == "" || h.accounts == nil || h.sessions == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}

	now := h.now().UTC()
	claims, err := verifySessionJWT(cfg.SessionSecret, token, now, false)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}

	userID, err := strconv.ParseUint(claims.Sub, 10, 64)
	if err != nil || userID == 0 {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}

	sessionRecord, err := h.sessions.FindBySession(r.Context(), claims.JTI)
	if err != nil || sessionRecord == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if sessionRecord.RevokedAt != nil || sessionRecord.ExpiredAt <= now.Unix() || sessionRecord.UserID != uint(userID) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}

	account, err := h.accounts.FindByID(r.Context(), uint(userID))
	if err != nil || account == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}

	writeJSON(w, http.StatusOK, authUserResponse{
		ID:        account.ID,
		GitHubID:  account.GitHubID,
		Username:  account.Username,
		Name:      account.Name,
		Email:     account.Email,
		AvatarURL: account.AvatarURL,
	})
}

// Logout handles POST /api/v1/auth/logout.
// It revokes the server-side session (when present) and clears the auth cookie.
func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	cfg := h.configProvider()
	cookieName := sessionCookieName(cfg)
	token := extractSessionToken(r, cookieName)

	if token != "" && cfg.SessionSecret != "" && h.sessions != nil {
		if claims, err := verifySessionJWT(cfg.SessionSecret, token, h.now().UTC(), true); err == nil && claims.JTI != "" {
			if err := h.sessions.Revoke(r.Context(), claims.JTI, h.now().UTC().Unix()); err != nil {
				log.Printf("auth: revoke session failed: %v", err)
			}
		}
	}

	secure := isSecureCookie(cfg, r)
	clearCookie(w, cookieName, cfg.CookieDomain, secure)
	clearCookie(w, oauthStateCookieName, cfg.CookieDomain, secure)

	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *AuthHandler) exchangeGitHubCode(ctx context.Context, cfg configkit.Auth, code string) (string, error) {
	form := url.Values{}
	form.Set("client_id", cfg.GitHubClientID)
	form.Set("client_secret", cfg.GitHubClientSecret)
	form.Set("code", code)
	form.Set("redirect_uri", cfg.GitHubRedirectURI)

	endpoint := strings.TrimRight(h.githubBaseURL, "/") + "/login/oauth/access_token"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", githubUserAgent)

	resp, err := h.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("github token endpoint returned status %d", resp.StatusCode)
	}

	var tokenResp githubTokenResponse
	if err := json.Unmarshal(body, &tokenResp); err != nil {
		return "", err
	}
	if tokenResp.Error != "" {
		return "", fmt.Errorf("github oauth error: %s (%s)", tokenResp.Error, tokenResp.ErrorDescription)
	}
	if tokenResp.AccessToken == "" {
		return "", errors.New("empty access_token in github response")
	}

	return tokenResp.AccessToken, nil
}

func (h *AuthHandler) fetchGitHubUser(ctx context.Context, accessToken string) (*githubUserProfile, error) {
	endpoint := strings.TrimRight(h.githubAPIBase, "/") + "/user"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", githubUserAgent)

	resp, err := h.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github /user returned status %d", resp.StatusCode)
	}

	var profile githubUserProfile
	if err := json.Unmarshal(body, &profile); err != nil {
		return nil, err
	}
	if profile.ID <= 0 || strings.TrimSpace(profile.Login) == "" {
		return nil, errors.New("invalid github user profile")
	}
	return &profile, nil
}

func (h *AuthHandler) fetchGitHubPrimaryEmail(ctx context.Context, accessToken string) (string, error) {
	endpoint := strings.TrimRight(h.githubAPIBase, "/") + "/user/emails"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", githubUserAgent)

	resp, err := h.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("github /user/emails returned status %d", resp.StatusCode)
	}

	var emails []githubUserEmail
	if err := json.Unmarshal(body, &emails); err != nil {
		return "", err
	}
	return selectGitHubEmail(emails), nil
}

func selectGitHubEmail(emails []githubUserEmail) string {
	for _, e := range emails {
		if e.Primary && e.Verified && strings.TrimSpace(e.Email) != "" {
			return strings.TrimSpace(e.Email)
		}
	}
	for _, e := range emails {
		if e.Verified && strings.TrimSpace(e.Email) != "" {
			return strings.TrimSpace(e.Email)
		}
	}
	for _, e := range emails {
		if e.Primary && strings.TrimSpace(e.Email) != "" {
			return strings.TrimSpace(e.Email)
		}
	}
	for _, e := range emails {
		if strings.TrimSpace(e.Email) != "" {
			return strings.TrimSpace(e.Email)
		}
	}
	return ""
}

func (h *AuthHandler) redirectLoginError(w http.ResponseWriter, r *http.Request, cfg configkit.Auth, redirectTarget, code string) {
	target := frontendBaseURL(cfg) + "/login?error=" + url.QueryEscape(code)
	if redirectTarget != "" {
		if parsed, err := url.Parse(redirectTarget); err == nil {
			q := parsed.Query()
			q.Set("error", code)
			parsed.RawQuery = q.Encode()
			parsed.Fragment = ""
			target = parsed.String()
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, target, http.StatusFound)
}

func validateFrontendRedirect(cfg configkit.Auth, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}

	host := strings.ToLower(u.Hostname())
	if host == "localhost" || host == "127.0.0.1" {
		u.Fragment = ""
		return u.String()
	}

	if base, err := url.Parse(frontendBaseURL(cfg)); err == nil && base.Host != "" {
		if strings.EqualFold(u.Scheme, base.Scheme) && strings.EqualFold(u.Host, base.Host) {
			u.Fragment = ""
			return u.String()
		}
	}

	return ""
}

func appendTokenFragment(target, token string) string {
	u, err := url.Parse(target)
	if err != nil {
		return target
	}
	frag := url.Values{}
	frag.Set("token", token)
	u.Fragment = frag.Encode()
	return u.String()
}

func frontendBaseURL(cfg configkit.Auth) string {
	base := strings.TrimRight(strings.TrimSpace(cfg.FrontendBaseURL), "/")
	if base == "" {
		return configkit.DefaultFrontendBaseURL
	}
	return base
}

func sessionCookieName(cfg configkit.Auth) string {
	if strings.TrimSpace(cfg.SessionCookieName) != "" {
		return strings.TrimSpace(cfg.SessionCookieName)
	}
	return configkit.DefaultSessionCookieName
}

func isSecureCookie(cfg configkit.Auth, r *http.Request) bool {
	if cfg.CookieSecure != nil {
		return *cfg.CookieSecure
	}
	if r != nil {
		if r.TLS != nil {
			return true
		}
		if strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			return true
		}
	}
	if strings.HasPrefix(strings.ToLower(cfg.GitHubRedirectURI), "https://") {
		return true
	}
	if strings.HasPrefix(strings.ToLower(cfg.FrontendBaseURL), "https://") {
		return true
	}
	return false
}

func clearCookie(w http.ResponseWriter, name, domain string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/",
		Domain:   domain,
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func extractSessionToken(r *http.Request, cookieName string) string {
	if cookie, err := r.Cookie(cookieName); err == nil && strings.TrimSpace(cookie.Value) != "" {
		return strings.TrimSpace(cookie.Value)
	}
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(authHeader) > 7 && strings.EqualFold(authHeader[:7], "Bearer ") {
		return strings.TrimSpace(authHeader[7:])
	}
	return ""
}

func sanitizeErrorCode(raw string) string {
	if raw == "" {
		return "oauth_error"
	}
	for _, ch := range raw {
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-') {
			return "oauth_error"
		}
	}
	return raw
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
