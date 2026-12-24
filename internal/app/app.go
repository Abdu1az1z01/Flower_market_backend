// Package app wires configuration, storage, provider adapters, services and HTTP.
package app

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/Abdu1az1z01/flower_market_backend/internal/adapters"
	"github.com/Abdu1az1z01/flower_market_backend/internal/config"
	"github.com/Abdu1az1z01/flower_market_backend/internal/datastore"
	"github.com/Abdu1az1z01/flower_market_backend/internal/httpapi"
	"github.com/Abdu1az1z01/flower_market_backend/internal/repository"
	"github.com/Abdu1az1z01/flower_market_backend/internal/security"
	"github.com/Abdu1az1z01/flower_market_backend/internal/service"
)

type App struct {
	Cfg    config.Config
	Log    *slog.Logger
	Store  datastore.Store
	Svc    *service.Service
	Server *httpapi.Server
	Outbox *adapters.Outbox
}

// NewLogger returns a JSON logger (structured logs, NFR-5.4).
func NewLogger(env string) *slog.Logger {
	lvl := slog.LevelInfo
	if os.Getenv("LOG_LEVEL") == "debug" {
		lvl = slog.LevelDebug
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lvl})).With("service", "florist-api", "env", env)
}

// OpenStore connects to MongoDB (or memory for demos) and ensures indexes.
func OpenStore(ctx context.Context, cfg config.Config, log *slog.Logger) (datastore.Store, error) {
	var st datastore.Store
	if cfg.Store == "memory" {
		if cfg.IsProduction() {
			return nil, fmt.Errorf("STORE=memory is not allowed in production")
		}
		log.Warn("using the in-memory store: data is lost on restart")
		st = datastore.NewMemory()
	} else {
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		m, err := datastore.ConnectMongo(cctx, cfg.MongoURI, cfg.MongoDB)
		if err != nil {
			return nil, fmt.Errorf("mongo connect: %w", err)
		}
		if !m.TxSupported() {
			log.Warn("MongoDB is standalone: multi-document transactions are off (use a replica set in production, NFR-3.3)")
		}
		st = m
	}
	if err := st.EnsureIndexes(ctx, repository.Indexes); err != nil {
		return nil, fmt.Errorf("indexes: %w", err)
	}
	return st, nil
}

// Build assembles the application around an existing store.
func Build(cfg config.Config, log *slog.Logger, st datastore.Store) (*App, error) {
	if cfg.IsProduction() {
		for k, v := range map[string]string{"JWT_SECRET": cfg.JWTSecret, "ENCRYPTION_KEY": cfg.EncryptionKey, "FILE_SIGNING_KEY": cfg.FileSigningKey, "WEBHOOK_SECRET": cfg.WebhookSecret} {
			if len(v) < 32 || len(v) >= 3 && v[:3] == "dev" {
				return nil, fmt.Errorf("%s must be set to a strong secret (32+ chars) in production", k)
			}
		}
	}
	ciph, err := security.NewCipher(cfg.EncryptionKey)
	if err != nil {
		return nil, err
	}
	outbox := &adapters.Outbox{}
	var storage adapters.Storage = &adapters.LocalStorage{Dir: cfg.StorageDir}
	if cfg.StorageProvider == "memory" {
		storage = adapters.NewMemoryStorage()
	}
	svc := service.New(service.Deps{
		Cfg: cfg, Repos: repository.New(st), Log: log,
		Payments: &adapters.MockPayments{Secret: cfg.WebhookSecret, BaseURL: cfg.PublicURL},
		Delivery: adapters.NewMockDelivery(cfg.WebhookSecret, adapters.ParseZones(cfg.DeliveryZones)),
		Maps:     adapters.HaversineMaps{},
		Push:     &adapters.LogPush{Log: log, Outbox: outbox},
		Mailer:   &adapters.LogMailer{Log: log, Outbox: outbox},
		Storage:  storage,
		FX:       adapters.StaticFX{},
		JWT:      security.NewJWT(cfg.JWTSecret),
		Cipher:   ciph,
		Signer:   security.NewURLSigner(cfg.FileSigningKey),
	})
	srv := httpapi.New(cfg, svc, log, outbox)
	return &App{Cfg: cfg, Log: log, Store: st, Svc: svc, Server: srv, Outbox: outbox}, nil
}
