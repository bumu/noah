package configkit

import (
	"log"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/viper"
)

const (
	DefaultFrontendBaseURL   = "/noah-web"
	DefaultSessionCookieName = "noah_session"
	DefaultSessionTTLSeconds = 7 * 24 * 3600
)

var CfgFile string

type Config struct {
	GitHubWebhookSecret string `mapstructure:"github_webhook_secret"`
	Addr                string `mapstructure:"addr" default:":8080"`
	RedisURL            string `mapstructure:"redis_url"`
	DatabaseURL         string `mapstructure:"database_url"`
	Ipdb                Ipdb   `mapstructure:"ipdb"`
	Auth                Auth   `mapstructure:"auth"`
	CORS                CORS   `mapstructure:"cors"`

	// Optional top-level YAML aliases for auth settings.
	GitHubClientID     string `mapstructure:"github_client_id"`
	GitHubClientSecret string `mapstructure:"github_client_secret"`
	GitHubRedirectURI  string `mapstructure:"github_redirect_uri"`
	FrontendBaseURL    string `mapstructure:"frontend_base_url"`
	SessionSecret      string `mapstructure:"session_secret"`
	JWTSecret          string `mapstructure:"jwt_secret"`
}

type Auth struct {
	GitHubClientID     string `mapstructure:"github_client_id"`
	GitHubClientSecret string `mapstructure:"github_client_secret"`
	GitHubRedirectURI  string `mapstructure:"github_redirect_uri"`
	FrontendBaseURL    string `mapstructure:"frontend_base_url"`
	SessionSecret      string `mapstructure:"session_secret"`
	SessionCookieName  string `mapstructure:"session_cookie_name"`
	SessionTTLSeconds  int    `mapstructure:"session_ttl_seconds"`
	CookieDomain       string `mapstructure:"cookie_domain"`
	CookieSecure       *bool  `mapstructure:"cookie_secure"`
}

type Ipdb struct {
	Path string `mapstructure:"path"`
	Ipv4 string `mapstructure:"ipv4"`
	Ipv6 string `mapstructure:"ipv6"`
}

type CORS struct {
	AllowedOrigins []string `mapstructure:"allowed_origins"`
}

var GlobalConfig Config

func Init() {
	// log.Println("Load config ", CfgFile)
	viper.SetConfigName(CfgFile)

	viper.SetConfigType("yaml")
	viper.AddConfigPath(".")
	viper.AddConfigPath("/app/")

	if err := viper.ReadInConfig(); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); ok {
			panic("Configfile not found: " + CfgFile)
		}
	}

	err := viper.Unmarshal(&GlobalConfig)
	if err != nil {
		log.Fatalf("unable to decode into struct, %v", err)
	}

	GlobalConfig.Auth = ResolveAuthConfig()
	GlobalConfig.Ipdb = ResolveIpdbConfig()

	log.Println("Using config file:", viper.ConfigFileUsed())
	log.Println("Read ipdb config from file:", GlobalConfig.Ipdb.EffectivePath())
}

// EffectivePath returns the configured dual-stack ipdb path, falling back to legacy ipv4.
func (c Ipdb) EffectivePath() string {
	if p := strings.TrimSpace(c.Path); p != "" {
		return p
	}
	return strings.TrimSpace(c.Ipv4)
}

// ResolveIpdbConfig merges ipdb config from YAML with environment variables (highest precedence).
func ResolveIpdbConfig() Ipdb {
	return resolveIpdbConfigFrom(GlobalConfig.Ipdb, os.LookupEnv)
}

func resolveIpdbConfigFrom(cfg Ipdb, lookupEnv func(string) (string, bool)) Ipdb {
	ipdbCfg := cfg
	if v := firstNonEmptyEnv(lookupEnv, "IPDB_PATH"); v != "" {
		ipdbCfg.Path = v
	}
	ipdbCfg.Path = strings.TrimSpace(ipdbCfg.Path)
	ipdbCfg.Ipv4 = strings.TrimSpace(ipdbCfg.Ipv4)
	ipdbCfg.Ipv6 = strings.TrimSpace(ipdbCfg.Ipv6)
	return ipdbCfg
}

// ResolveAllowedCORSOrigins returns the configured CORS origin allowlist,
// combining CORS_ALLOWED_ORIGINS (comma-separated), cors.allowed_origins, and
// the origin derived from auth.frontend_base_url when it is an absolute URL.
func ResolveAllowedCORSOrigins() []string {
	return resolveAllowedCORSOriginsFrom(GlobalConfig, os.LookupEnv)
}

func resolveAllowedCORSOriginsFrom(cfg Config, lookupEnv func(string) (string, bool)) []string {
	seen := make(map[string]struct{})
	var origins []string
	add := func(raw string) {
		trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
		if trimmed == "" {
			return
		}
		if _, exists := seen[trimmed]; exists {
			return
		}
		seen[trimmed] = struct{}{}
		origins = append(origins, trimmed)
	}

	if envVal := firstNonEmptyEnv(lookupEnv, "CORS_ALLOWED_ORIGINS"); envVal != "" {
		for _, item := range strings.Split(envVal, ",") {
			add(item)
		}
	} else {
		for _, item := range cfg.CORS.AllowedOrigins {
			add(item)
		}
	}

	auth := resolveAuthConfigFrom(cfg, lookupEnv)
	if u, err := url.Parse(auth.FrontendBaseURL); err == nil && u.Scheme != "" && u.Host != "" {
		add(u.Scheme + "://" + u.Host)
	}

	return origins
}

// ResolveAuthConfig merges auth config from YAML (nested auth block or top-level keys)
// with environment variables (highest precedence) and applies defaults.
func ResolveAuthConfig() Auth {
	return resolveAuthConfigFrom(GlobalConfig, os.LookupEnv)
}

func resolveAuthConfigFrom(cfg Config, lookupEnv func(string) (string, bool)) Auth {
	auth := cfg.Auth

	if auth.GitHubClientID == "" {
		auth.GitHubClientID = cfg.GitHubClientID
	}
	if auth.GitHubClientSecret == "" {
		auth.GitHubClientSecret = cfg.GitHubClientSecret
	}
	if auth.GitHubRedirectURI == "" {
		auth.GitHubRedirectURI = cfg.GitHubRedirectURI
	}
	if auth.FrontendBaseURL == "" {
		auth.FrontendBaseURL = cfg.FrontendBaseURL
	}
	if auth.SessionSecret == "" {
		if cfg.SessionSecret != "" {
			auth.SessionSecret = cfg.SessionSecret
		} else {
			auth.SessionSecret = cfg.JWTSecret
		}
	}

	if v := firstNonEmptyEnv(lookupEnv, "GITHUB_CLIENT_ID"); v != "" {
		auth.GitHubClientID = v
	}
	if v := firstNonEmptyEnv(lookupEnv, "GITHUB_CLIENT_SECRET"); v != "" {
		auth.GitHubClientSecret = v
	}
	if v := firstNonEmptyEnv(lookupEnv, "GITHUB_REDIRECT_URI"); v != "" {
		auth.GitHubRedirectURI = v
	}
	if v := firstNonEmptyEnv(lookupEnv, "FRONTEND_BASE_URL"); v != "" {
		auth.FrontendBaseURL = v
	}
	if v := firstNonEmptyEnv(lookupEnv, "AUTH_SESSION_SECRET", "SESSION_SECRET", "JWT_SECRET"); v != "" {
		auth.SessionSecret = v
	}
	if v := firstNonEmptyEnv(lookupEnv, "AUTH_COOKIE_NAME", "SESSION_COOKIE_NAME"); v != "" {
		auth.SessionCookieName = v
	}
	if v := firstNonEmptyEnv(lookupEnv, "AUTH_COOKIE_DOMAIN", "SESSION_COOKIE_DOMAIN"); v != "" {
		auth.CookieDomain = v
	}
	if v := firstNonEmptyEnv(lookupEnv, "AUTH_COOKIE_SECURE", "SESSION_COOKIE_SECURE"); v != "" {
		if parsed, err := strconv.ParseBool(v); err == nil {
			auth.CookieSecure = &parsed
		}
	}
	if v := firstNonEmptyEnv(lookupEnv, "AUTH_SESSION_TTL_SECONDS", "SESSION_TTL_SECONDS"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			auth.SessionTTLSeconds = parsed
		}
	}

	auth.GitHubClientID = strings.TrimSpace(auth.GitHubClientID)
	auth.GitHubClientSecret = strings.TrimSpace(auth.GitHubClientSecret)
	auth.GitHubRedirectURI = strings.TrimSpace(auth.GitHubRedirectURI)
	auth.FrontendBaseURL = strings.TrimRight(strings.TrimSpace(auth.FrontendBaseURL), "/")
	if auth.FrontendBaseURL == "" {
		auth.FrontendBaseURL = DefaultFrontendBaseURL
	}
	if auth.SessionCookieName == "" {
		auth.SessionCookieName = DefaultSessionCookieName
	}
	if auth.SessionTTLSeconds <= 0 {
		auth.SessionTTLSeconds = DefaultSessionTTLSeconds
	}

	return auth
}

func firstNonEmptyEnv(lookupEnv func(string) (string, bool), keys ...string) string {
	for _, key := range keys {
		if v, ok := lookupEnv(key); ok {
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}
