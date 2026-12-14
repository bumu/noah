package configkit

import "testing"

func TestResolveAuthConfigEnvOverridesYAML(t *testing.T) {
	cfg := Config{
		Auth: Auth{
			GitHubClientID:     "yaml-id",
			GitHubClientSecret: "yaml-secret",
			GitHubRedirectURI:  "https://yaml.example.com/callback",
			FrontendBaseURL:    "https://yaml.example.com/noah-web/",
			SessionSecret:      "yaml-session-secret",
		},
	}

	env := map[string]string{
		"GITHUB_CLIENT_ID":     "env-id",
		"GITHUB_CLIENT_SECRET": "env-secret",
		"GITHUB_REDIRECT_URI":  "https://airdb.com/api/v1/auth/github/callback",
		"FRONTEND_BASE_URL":    "https://airdb.com/noah-web/",
		"SESSION_SECRET":       "env-session-secret",
		"AUTH_COOKIE_SECURE":   "true",
		"SESSION_TTL_SECONDS":  "3600",
	}

	got := resolveAuthConfigFrom(cfg, func(key string) (string, bool) {
		v, ok := env[key]
		return v, ok
	})

	if got.GitHubClientID != "env-id" {
		t.Fatalf("GitHubClientID = %q, want env-id", got.GitHubClientID)
	}
	if got.GitHubClientSecret != "env-secret" {
		t.Fatalf("GitHubClientSecret = %q, want env-secret", got.GitHubClientSecret)
	}
	if got.GitHubRedirectURI != "https://airdb.com/api/v1/auth/github/callback" {
		t.Fatalf("GitHubRedirectURI = %q", got.GitHubRedirectURI)
	}
	if got.FrontendBaseURL != "https://airdb.com/noah-web" {
		t.Fatalf("FrontendBaseURL = %q, want trimmed URL", got.FrontendBaseURL)
	}
	if got.SessionSecret != "env-session-secret" {
		t.Fatalf("SessionSecret = %q, want env-session-secret", got.SessionSecret)
	}
	if got.CookieSecure == nil || !*got.CookieSecure {
		t.Fatalf("CookieSecure = %v, want true", got.CookieSecure)
	}
	if got.SessionTTLSeconds != 3600 {
		t.Fatalf("SessionTTLSeconds = %d, want 3600", got.SessionTTLSeconds)
	}
	if got.SessionCookieName != DefaultSessionCookieName {
		t.Fatalf("SessionCookieName = %q, want %q", got.SessionCookieName, DefaultSessionCookieName)
	}
}

func TestResolveAuthConfigDefaultsAndAliases(t *testing.T) {
	cfg := Config{
		GitHubClientID: "top-level-id",
		JWTSecret:      "top-level-jwt",
	}

	got := resolveAuthConfigFrom(cfg, func(string) (string, bool) {
		return "", false
	})

	if got.GitHubClientID != "top-level-id" {
		t.Fatalf("GitHubClientID = %q, want top-level-id", got.GitHubClientID)
	}
	if got.SessionSecret != "top-level-jwt" {
		t.Fatalf("SessionSecret = %q, want top-level-jwt", got.SessionSecret)
	}
	if got.FrontendBaseURL != DefaultFrontendBaseURL {
		t.Fatalf("FrontendBaseURL = %q, want %q", got.FrontendBaseURL, DefaultFrontendBaseURL)
	}
	if got.SessionTTLSeconds != DefaultSessionTTLSeconds {
		t.Fatalf("SessionTTLSeconds = %d, want %d", got.SessionTTLSeconds, DefaultSessionTTLSeconds)
	}
}

func TestResolveIpdbConfig(t *testing.T) {
	cfg := Ipdb{
		Path: " /data/ipdb/ip_dualstack.ipdb ",
		Ipv4: "/legacy/v4.ipdb",
	}

	got := resolveIpdbConfigFrom(cfg, func(string) (string, bool) {
		return "", false
	})
	if got.Path != "/data/ipdb/ip_dualstack.ipdb" {
		t.Fatalf("Path = %q, want /data/ipdb/ip_dualstack.ipdb", got.Path)
	}
	if got.EffectivePath() != "/data/ipdb/ip_dualstack.ipdb" {
		t.Fatalf("EffectivePath = %q, want /data/ipdb/ip_dualstack.ipdb", got.EffectivePath())
	}

	gotEnv := resolveIpdbConfigFrom(cfg, func(key string) (string, bool) {
		if key == "IPDB_PATH" {
			return "/env/ip_dualstack.ipdb", true
		}
		return "", false
	})
	if gotEnv.Path != "/env/ip_dualstack.ipdb" {
		t.Fatalf("env override Path = %q, want /env/ip_dualstack.ipdb", gotEnv.Path)
	}

	legacy := resolveIpdbConfigFrom(Ipdb{Ipv4: "/legacy/v4.ipdb"}, func(string) (string, bool) {
		return "", false
	})
	if legacy.EffectivePath() != "/legacy/v4.ipdb" {
		t.Fatalf("legacy EffectivePath = %q, want /legacy/v4.ipdb", legacy.EffectivePath())
	}
}

func TestResolveAllowedCORSOrigins(t *testing.T) {
	cfg := Config{
		Auth: Auth{
			FrontendBaseURL: "https://airdb.com/noah-web",
		},
		CORS: CORS{
			AllowedOrigins: []string{"https://console.airdb.com/"},
		},
	}

	got := resolveAllowedCORSOriginsFrom(cfg, func(string) (string, bool) { return "", false })
	want := []string{"https://console.airdb.com", "https://airdb.com"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("ResolveAllowedCORSOrigins = %v, want %v", got, want)
	}

	gotEnv := resolveAllowedCORSOriginsFrom(cfg, func(key string) (string, bool) {
		if key == "CORS_ALLOWED_ORIGINS" {
			return "https://app.example.com, https://admin.example.com/", true
		}
		return "", false
	})
	wantEnv := []string{"https://app.example.com", "https://admin.example.com", "https://airdb.com"}
	if len(gotEnv) != len(wantEnv) || gotEnv[0] != wantEnv[0] || gotEnv[1] != wantEnv[1] || gotEnv[2] != wantEnv[2] {
		t.Fatalf("env override origins = %v, want %v", gotEnv, wantEnv)
	}
}
