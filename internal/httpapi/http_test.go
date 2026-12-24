package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Abdu1az1z01/flower_market_backend/internal/app"
	"github.com/Abdu1az1z01/flower_market_backend/internal/config"
	"github.com/Abdu1az1z01/flower_market_backend/internal/datastore"
	"github.com/Abdu1az1z01/flower_market_backend/internal/repository"
	"github.com/Abdu1az1z01/flower_market_backend/internal/security"
	"github.com/Abdu1az1z01/flower_market_backend/internal/seed"
)

type client struct {
	t   *testing.T
	srv *httptest.Server
	tok string
}

func (c *client) do(method, path string, body any, want int) map[string]any {
	c.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.srv.URL+path, r)
	req.Header.Set("Content-Type", "application/json")
	if c.tok != "" {
		req.Header.Set("Authorization", "Bearer "+c.tok)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		c.t.Fatalf("%s %s: status %d, want %d: %s", method, path, res.StatusCode, want, raw)
	}
	out := map[string]any{}
	if len(raw) > 0 && raw[0] == '{' {
		_ = json.Unmarshal(raw, &out)
	} else if len(raw) > 0 && raw[0] == '[' {
		var list []any
		_ = json.Unmarshal(raw, &list)
		out["list"] = list
	}
	return out
}

func get(m map[string]any, path string) any {
	var cur any = m
	for _, p := range strings.Split(path, ".") {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[p]
	}
	return cur
}

func setup(t *testing.T) (*httptest.Server, *app.App) {
	security.SetBcryptCost(4)
	cfg := config.Load()
	cfg.Env, cfg.StorageProvider, cfg.EnableDevRoutes = "test", "memory", true
	st := datastore.NewMemory()
	if err := st.EnsureIndexes(context.Background(), repository.Indexes); err != nil {
		t.Fatal(err)
	}
	a, err := app.Build(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), st)
	if err != nil {
		t.Fatal(err)
	}
	if err := seed.Demo(context.Background(), a.Svc); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a.Server.Handler())
	t.Cleanup(srv.Close)
	return srv, a
}

func TestHTTPFlow(t *testing.T) {
	srv, _ := setup(t)
	guest := &client{t: t, srv: srv}
	guest.do("GET", "/healthz", nil, 200)
	list := guest.do("GET", "/api/v1/products?flower=peony&sort=rating", nil, 200)
	if get(list, "total").(float64) < 1 {
		t.Fatal("catalog empty")
	}
	guest.do("GET", "/api/v1/cart", nil, 401)
	guest.do("POST", "/api/v1/auth/login", map[string]any{"email": "anna@example.com", "password": "Flowers123", "extra": 1}, 400) // strict JSON

	// customer
	anna := &client{t: t, srv: srv}
	res := anna.do("POST", "/api/v1/auth/login", map[string]any{"email": "anna@example.com", "password": "Flowers123"}, 200)
	if get(res, "home") != "marketplace" {
		t.Fatal("customer lands in the marketplace")
	}
	anna.tok = get(res, "tokens.accessToken").(string)
	anna.do("GET", "/api/v1/seller/shop", nil, 403) // UI mode can't grant seller access
	prods := anna.do("GET", "/api/v1/products?q=peony", nil, 200)
	first := prods["items"].([]any)[0].(map[string]any)
	variant := first["variants"].([]any)[0].(map[string]any)
	anna.do("POST", "/api/v1/cart/items", map[string]any{"productId": first["id"], "variantId": variant["id"], "quantity": 1}, 200)
	order := anna.do("POST", "/api/v1/orders", map[string]any{"method": "delivery", "addressId": "", "address": map[string]any{"line1": "Tverskaya 7", "city": "Moscow", "lat": 55.7449, "lng": 37.6036},
		"recipient": map[string]any{"name": "Mom", "phone": "+79991112233"}, "paymentMethod": "card"}, 201)
	if get(order, "status") != "pending" {
		t.Fatalf("order %v", order)
	}
	// pay through the simulated provider
	payID := get(order, "payment.id").(string)
	req, _ := http.NewRequest("POST", srv.URL+"/dev/mock/checkout/"+payID+"/succeed?json=1", nil)
	r2, err := http.DefaultClient.Do(req)
	if err != nil || r2.StatusCode != 200 {
		t.Fatalf("mock pay: %v %v", err, r2.Status)
	}
	got := anna.do("GET", "/api/v1/orders/"+get(order, "id").(string), nil, 200)
	if get(got, "status") != "confirmed" {
		t.Fatalf("after pay: %v", get(got, "status"))
	}

	// florist sees the suborder
	irina := &client{t: t, srv: srv}
	res = irina.do("POST", "/api/v1/auth/login", map[string]any{"email": "irina@bloom.example", "password": "Flowers123"}, 200)
	irina.tok = get(res, "tokens.accessToken").(string)
	subs := irina.do("GET", "/api/v1/seller/suborders?status=new", nil, 200)
	if get(subs, "total").(float64) != 1 {
		t.Fatalf("seller suborders %v", subs)
	}
	irina.do("POST", "/api/v1/cart/items", map[string]any{"productId": first["id"], "variantId": variant["id"]}, 403) // own product

	// admin: password → 2FA challenge → tokens
	adm := &client{t: t, srv: srv}
	res = adm.do("POST", "/api/v1/auth/login", map[string]any{"email": "admin@flowershop.example", "password": "Admin12345"}, 200)
	if get(res, "twoFactorRequired") != true || get(res, "tokens") != nil {
		t.Fatal("admin must get a challenge")
	}
	res = adm.do("POST", "/api/v1/auth/2fa/verify", map[string]any{"challengeToken": res["challengeToken"], "code": security.TOTPCode(seed.DemoTOTPSecret, time.Now())}, 200)
	adm.tok = get(res, "tokens.accessToken").(string)
	adm.do("GET", "/api/v1/admin/stats", nil, 200)
	adm.do("GET", "/api/v1/admin/admins", nil, 200)
	anna.do("GET", "/api/v1/admin/stats", nil, 403)

	// errors carry a stable code
	e := anna.do("POST", "/api/v1/reviews", map[string]any{"productId": first["id"], "suborderId": "x", "rating": 5}, 403)
	if get(e, "error.code") != "review_not_allowed" || get(e, "error.requestId") == "" {
		t.Fatalf("error body %v", e)
	}

	spec := guest.do("GET", "/api/v1/openapi.json", nil, 200)
	paths := spec["paths"].(map[string]any)
	if len(paths) < 80 {
		t.Fatalf("openapi paths = %d", len(paths))
	}
}
