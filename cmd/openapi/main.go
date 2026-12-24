// Command openapi prints the OpenAPI document generated from the route table:
//
//	go run ./cmd/openapi > api/openapi.json
package main

import (
	"encoding/json"
	"os"

	"github.com/Abdu1az1z01/flower_market_backend/internal/app"
	"github.com/Abdu1az1z01/flower_market_backend/internal/config"
	"github.com/Abdu1az1z01/flower_market_backend/internal/datastore"
)

func main() {
	cfg := config.Load()
	cfg.PublicURL = "https://api.florist.example"
	cfg.EnableDevRoutes = false
	a, err := app.Build(cfg, app.NewLogger("tool"), datastore.NewMemory())
	if err != nil {
		panic(err)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(a.Server.OpenAPI())
}
