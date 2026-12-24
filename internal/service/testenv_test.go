package service

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Abdu1az1z01/flower_market_backend/internal/adapters"
	"github.com/Abdu1az1z01/flower_market_backend/internal/config"
	"github.com/Abdu1az1z01/flower_market_backend/internal/datastore"
	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/repository"
	"github.com/Abdu1az1z01/flower_market_backend/internal/security"
)

// env is a complete application on the in-memory store (or a real MongoDB when
// TEST_MONGO_URI is set — CI runs both).
type env struct {
	t     *testing.T
	ctx   context.Context
	s     *Service
	clock time.Time
	cats  []string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	security.SetBcryptCost(4)
	ctx := context.Background()
	cfg := config.Load()
	cfg.Env = "test"
	cfg.BaseCurrency = "USD"
	cfg.WebhookSecret = "test-secret"
	cfg.DefaultTimeZone = "Europe/Moscow"
	cfg.CommissionPercent = 10
	var st datastore.Store = datastore.NewMemory()
	if uri := os.Getenv("TEST_MONGO_URI"); uri != "" {
		m, err := datastore.ConnectMongo(ctx, uri, "florist_test_"+strings.ToLower(security.RandomToken(6))[:8])
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = m.Drop(ctx); _ = m.Close(ctx) })
		st = m
	}
	if err := st.EnsureIndexes(ctx, repository.Indexes); err != nil {
		t.Fatal(err)
	}
	ciph, _ := security.NewCipher("test-encryption-key")
	e := &env{t: t, ctx: ctx}
	// Wednesday 10:00 Moscow time — shops (09:00–21:00) are open
	e.clock = time.Date(2026, 12, 23, 7, 0, 0, 0, time.UTC)
	e.s = New(Deps{
		Cfg: cfg, Repos: repository.New(st), Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Payments: &adapters.MockPayments{Secret: cfg.WebhookSecret, BaseURL: "http://api"},
		Delivery: adapters.NewMockDelivery(cfg.WebhookSecret, adapters.ParseZones(cfg.DeliveryZones)),
		Maps:     adapters.HaversineMaps{}, Push: &adapters.LogPush{Log: slog.New(slog.NewTextHandler(io.Discard, nil))},
		Mailer:  &adapters.LogMailer{Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Outbox: &adapters.Outbox{}},
		Storage: adapters.NewMemoryStorage(), FX: adapters.StaticFX{},
		JWT: security.NewJWT("test-jwt-secret-test-jwt-secret!!"), Cipher: ciph, Signer: security.NewURLSigner("sign"),
		Now: func() time.Time { return e.clock },
	})
	for _, n := range []string{"Bouquets", "Roses"} {
		c := domain.Category{ID: repository.NewID(), Name: n, Active: true, CreatedAt: e.clock, UpdatedAt: e.clock}
		if err := e.s.r.Categories.Insert(ctx, &c); err != nil {
			t.Fatal(err)
		}
		e.cats = append(e.cats, c.ID)
	}
	return e
}

func (e *env) must(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

// wantCode asserts a domain error code.
func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	de, ok := domain.AsError(err)
	if !ok || de.Code != code {
		t.Fatalf("want error %q, got %v", code, err)
	}
}

var phoneSeq = 1000

// customer registers an account and returns its actor.
func (e *env) customer(name string) *Actor {
	e.t.Helper()
	phoneSeq++
	res, err := e.s.Register(e.ctx, RegisterInput{FirstName: name, LastName: "Test", Email: strings.ToLower(name) + "@example.com",
		Phone: "+7999" + itoa7(phoneSeq), Password: "Flowers123", AcceptTerms: true}, "1.1.1.1", "test")
	e.must(err)
	a, err := e.s.Authenticate(e.ctx, res.Tokens.AccessToken, "1.1.1.1", "test")
	e.must(err)
	return a
}

func itoa7(n int) string {
	s := "0000000" + strings.TrimLeft(strings.Repeat("0", 7), "0")
	v := []byte(s[len(s)-7:])
	for i := 6; i >= 0 && n > 0; i-- {
		v[i] = byte('0' + n%10)
		n /= 10
	}
	return string(v)
}

func pngBytes() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(1, 1, color.RGBA{255, 0, 0, 255})
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func (e *env) upload(a *Actor, kind string) string {
	e.t.Helper()
	f, err := e.s.Upload(e.ctx, a, kind, "x.png", bytes.NewReader(pngBytes()))
	e.must(err)
	return f.ID
}

func (e *env) refresh(a *Actor) *Actor {
	e.t.Helper()
	b, err := e.s.Authenticate(e.ctx, e.tokenFor(a), "1.1.1.1", "test")
	e.must(err)
	return b
}

func (e *env) tokenFor(a *Actor) string {
	u, err := e.s.r.Users.Get(e.ctx, a.UserID)
	e.must(err)
	t, err := e.s.issueTokens(e.ctx, u, false, "", "")
	e.must(err)
	return t.AccessToken
}

func hours() []domain.OpeningHours {
	h := []domain.OpeningHours{}
	for d := 0; d < 7; d++ {
		h = append(h, domain.OpeningHours{Day: d, Open: "09:00", Close: "21:00"})
	}
	return h
}

// florist creates a customer, makes them a seller and returns the refreshed actor.
func (e *env) florist(name string, lat, lng float64) *Actor {
	e.t.Helper()
	a := e.customer(name)
	doc := e.upload(a, domain.FileDocument)
	_, err := e.s.BecomeSeller(e.ctx, a, BecomeSellerInput{ShopName: name + " Flowers", Address: "Main St 1", City: "Moscow",
		Location: &domain.GeoPoint{Lat: lat, Lng: lng}, OpeningHours: hours(), Documents: []DocumentInput{{FileID: doc, Type: "business_registration"}}, AcceptTerms: true})
	e.must(err)
	return e.refresh(a)
}

func (e *env) product(f *Actor, name string, price int64) *ProductView {
	e.t.Helper()
	img := e.upload(f, domain.FileProductImage)
	p, err := e.s.CreateProduct(e.ctx, f, ProductInput{Name: name, Description: "Nice", CategoryID: e.cats[0], Images: []string{img},
		FlowerTypes: []string{"rose"}, Variants: []VariantInput{{Name: "M", Price: price}, {Name: "L", Price: price * 2}}})
	e.must(err)
	return p
}

func (e *env) add(a *Actor, p *ProductView, qty int) error {
	_, err := e.s.AddToCart(e.ctx, a, CartItemInput{ProductID: p.ID, VariantID: p.Variants[0].ID, Quantity: qty})
	return err
}

var lat0, lng0 = 55.7449, 37.6036

func deliveryCheckout(pay string) CheckoutInput {
	la, ln := lat0, lng0
	return CheckoutInput{Method: domain.MethodDelivery, Recipient: domain.Recipient{Name: "Mom", Phone: "+79991112233"},
		Address: &AddressInput{Line1: "Tverskaya 7", City: "Moscow", Lat: &la, Lng: &ln}, PaymentMethod: pay}
}

func (e *env) payEvent(p *domain.Payment, typ string) error {
	ev := adapters.PaymentEvent{EventID: "evt-" + security.RandomToken(6), Type: typ, ProviderRef: p.ProviderRef}
	if strings.HasPrefix(typ, "refund") && len(p.Refunds) > 0 {
		ev.RefundRef = p.Refunds[len(p.Refunds)-1].ProviderRef
	}
	body, sig := adapters.SignedPaymentEvent("test-secret", ev)
	return e.s.HandlePaymentWebhook(e.ctx, sig, body)
}

func (e *env) deliveryEvent(orderID string, ev adapters.DeliveryEvent) error {
	d, err := e.s.r.DeliveryOf(e.ctx, orderID)
	e.must(err)
	if ev.EventID == "" {
		ev.EventID = "d-" + security.RandomToken(6)
	}
	ev.ProviderRef = d.ProviderRef
	body, sig := adapters.SignedDeliveryEvent("test-secret", ev)
	return e.s.HandleDeliveryWebhook(e.ctx, sig, body)
}

func (e *env) order(id string) *domain.Order {
	o, err := e.s.r.Orders.Get(e.ctx, id)
	e.must(err)
	return o
}
