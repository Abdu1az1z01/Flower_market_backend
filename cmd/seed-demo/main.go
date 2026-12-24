// Command seed-demo loads demo shops, bouquets and accounts (development only).
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/Abdu1az1z01/flower_market_backend/internal/app"
	"github.com/Abdu1az1z01/flower_market_backend/internal/config"
	"github.com/Abdu1az1z01/flower_market_backend/internal/seed"
)

func main() {
	cfg := config.Load()
	if cfg.IsProduction() {
		fmt.Fprintln(os.Stderr, "refusing to load demo data in production")
		os.Exit(2)
	}
	log := app.NewLogger(cfg.Env)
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
	if err := seed.Demo(ctx, a.Svc); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("demo data ready — customer anna@example.com / Flowers123, florist irina@bloom.example / Flowers123,")
	fmt.Println("super admin admin@flowershop.example / Admin12345 (authenticator secret " + seed.DemoTOTPSecret + ")")
}
