// Command seed-superadmin creates the single Super Admin at initial setup (FR-1.4).
// It is run by the developer; there is no public registration for admins.
//
//	SUPERADMIN_EMAIL=owner@example.com SUPERADMIN_PASSWORD='…' go run ./cmd/seed-superadmin
//
// On first sign-in the Super Admin scans a QR code to set up the authenticator (2FA).
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/Abdu1az1z01/flower_market_backend/internal/app"
	"github.com/Abdu1az1z01/flower_market_backend/internal/config"
)

func main() {
	cfg := config.Load()
	log := app.NewLogger(cfg.Env)
	email, pw := os.Getenv("SUPERADMIN_EMAIL"), os.Getenv("SUPERADMIN_PASSWORD")
	if email == "" || pw == "" {
		fmt.Fprintln(os.Stderr, "set SUPERADMIN_EMAIL and SUPERADMIN_PASSWORD (8+ chars with letters and digits)")
		os.Exit(2)
	}
	ctx := context.Background()
	st, err := app.OpenStore(ctx, cfg, log)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer st.Close(ctx)
	a, err := app.Build(cfg, log, st)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	id, created, err := a.Svc.EnsureSuperAdmin(ctx, email, pw, envOr("SUPERADMIN_FIRST_NAME", "Super"), envOr("SUPERADMIN_LAST_NAME", "Admin"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if created {
		fmt.Println("Super Admin created:", id)
	} else {
		fmt.Println("A Super Admin already exists:", id, "(nothing changed — there is only one)")
	}
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
