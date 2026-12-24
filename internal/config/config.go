// Package config reads settings from environment variables (12-factor).
// Provider credentials belong in a secret store, never in the repository (SAD §9).
package config

import (
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Env         string // development | production | test
	HTTPAddr    string
	PublicURL   string // base URL of this API, used in signed file links
	WebURL      string // customer web app, used in password reset links
	AdminWebURL string
	CORSOrigins []string

	MongoURI string
	MongoDB  string
	// Store "memory" runs without MongoDB (demo/tests only).
	Store string

	JWTSecret       string
	AccessTokenTTL  time.Duration
	RefreshTokenTTL time.Duration
	EncryptionKey   string // 32+ chars, used for TOTP secrets at rest
	FileSigningKey  string

	// Login protection (FR-1.8). Customer/Florist limits are TBD-06; these are defaults.
	AdminMaxFailedLogins    int
	AdminLockout            time.Duration
	CustomerMaxFailedLogins int
	CustomerLockout         time.Duration
	PasswordResetTTL        time.Duration
	TwoFactorIssuer         string

	BaseCurrency      string
	CommissionPercent float64 // platform fee for payout records; settlement is TBD (FR-5.5)
	AllowCODForPickup bool    // TBD-02, default false
	DefaultTimeZone   string
	PickupHorizonDays int
	DeliveryZones     string // "Name:lat,lng,radiusKm;…" for the mock delivery partner

	// Providers (all TBD in the SRS; "mock" adapters are built in)
	PaymentProvider  string
	DeliveryProvider string
	StorageProvider  string
	StorageDir       string
	EmailProvider    string
	PushProvider     string
	FXProvider       string
	MapsProvider     string
	WebhookSecret    string

	// EnableDevRoutes exposes /dev/mock/* endpoints that simulate providers.
	EnableDevRoutes bool
	SeedDemo        bool
}

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil {
		return v
	}
	return def
}

func envFloat(k string, def float64) float64 {
	if v, err := strconv.ParseFloat(os.Getenv(k), 64); err == nil {
		return v
	}
	return def
}

func envBool(k string, def bool) bool {
	if v, err := strconv.ParseBool(os.Getenv(k)); err == nil {
		return v
	}
	return def
}

func envDur(k string, def time.Duration) time.Duration {
	if v, err := time.ParseDuration(os.Getenv(k)); err == nil {
		return v
	}
	return def
}

// Load reads the environment. Development defaults let `go run ./cmd/api` work out of the box.
func Load() Config {
	c := Config{
		Env:         env("APP_ENV", "development"),
		HTTPAddr:    env("HTTP_ADDR", ":8080"),
		PublicURL:   strings.TrimRight(env("PUBLIC_URL", "http://localhost:8080"), "/"),
		WebURL:      strings.TrimRight(env("WEB_URL", "http://localhost:4200"), "/"),
		AdminWebURL: strings.TrimRight(env("ADMIN_WEB_URL", "http://localhost:4300"), "/"),
		CORSOrigins: strings.Split(env("CORS_ORIGINS", "http://localhost:4200,http://localhost:4300"), ","),

		MongoURI: env("MONGO_URI", "mongodb://localhost:27017/?replicaSet=rs0&directConnection=true"),
		MongoDB:  env("MONGO_DB", "flower_market"),
		Store:    env("STORE", "mongo"),

		JWTSecret:       env("JWT_SECRET", "dev-only-change-me-dev-only-change-me"),
		AccessTokenTTL:  envDur("ACCESS_TOKEN_TTL", 15*time.Minute),
		RefreshTokenTTL: envDur("REFRESH_TOKEN_TTL", 30*24*time.Hour),
		EncryptionKey:   env("ENCRYPTION_KEY", "dev-only-encryption-key-32-bytes!!"),
		FileSigningKey:  env("FILE_SIGNING_KEY", "dev-only-file-signing-key"),

		AdminMaxFailedLogins:    envInt("ADMIN_MAX_FAILED_LOGINS", 5),
		AdminLockout:            envDur("ADMIN_LOCKOUT", 15*time.Minute),
		CustomerMaxFailedLogins: envInt("CUSTOMER_MAX_FAILED_LOGINS", 10),
		CustomerLockout:         envDur("CUSTOMER_LOCKOUT", 5*time.Minute),
		PasswordResetTTL:        envDur("PASSWORD_RESET_TTL", 30*time.Minute),
		TwoFactorIssuer:         env("TWO_FACTOR_ISSUER", "Florist Admin"),

		BaseCurrency:      strings.ToUpper(env("BASE_CURRENCY", "USD")),
		CommissionPercent: envFloat("COMMISSION_PERCENT", 0),
		AllowCODForPickup: envBool("ALLOW_COD_FOR_PICKUP", false),
		DefaultTimeZone:   env("DEFAULT_TIME_ZONE", "Europe/Moscow"),
		PickupHorizonDays: envInt("PICKUP_HORIZON_DAYS", 14),
		DeliveryZones:     env("DELIVERY_ZONES", "Moscow:55.7558,37.6173,40;Saint Petersburg:59.9343,30.3351,30"),

		PaymentProvider:  env("PAYMENT_PROVIDER", "mock"),
		DeliveryProvider: env("DELIVERY_PROVIDER", "mock"),
		StorageProvider:  env("STORAGE_PROVIDER", "local"),
		StorageDir:       env("STORAGE_DIR", "./data/files"),
		EmailProvider:    env("EMAIL_PROVIDER", "log"),
		PushProvider:     env("PUSH_PROVIDER", "log"),
		FXProvider:       env("FX_PROVIDER", "static"),
		MapsProvider:     env("MAPS_PROVIDER", "haversine"),
		WebhookSecret:    env("WEBHOOK_SECRET", "dev-webhook-secret"),

		SeedDemo: envBool("SEED_DEMO", false),
	}
	c.EnableDevRoutes = envBool("ENABLE_DEV_ROUTES", c.Env != "production")
	return c
}

// IsProduction is true in production.
func (c Config) IsProduction() bool { return c.Env == "production" }
