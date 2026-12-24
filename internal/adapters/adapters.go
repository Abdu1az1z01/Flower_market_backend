// Package adapters defines the provider ports (SAD §8). Every provider in the SRS is
// still TBD, so each port ships with a mock/local implementation that can be swapped
// for a real one without touching business modules.
package adapters

import (
	"context"
	"io"
	"time"

	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
)

// ---------- payment ----------

type PaymentRequest struct {
	PaymentID   string
	Amount      int64
	Currency    string
	Description string
	ReturnURL   string
}

type PaymentSession struct {
	ProviderRef string
	CheckoutURL string // where the client completes payment (hosted page / SDK)
}

type RefundResult struct {
	ProviderRef string
}

// PaymentEvent is a verified provider callback.
type PaymentEvent struct {
	EventID     string // used for idempotency
	Type        string // payment.succeeded | payment.failed | refund.succeeded | refund.failed
	ProviderRef string // payment reference
	RefundRef   string
}

type Payments interface {
	Name() string
	CreatePayment(ctx context.Context, r PaymentRequest) (PaymentSession, error)
	Refund(ctx context.Context, providerRef string, amount int64, reason string) (RefundResult, error)
	// ParseWebhook verifies the signature and decodes the event.
	ParseWebhook(signature string, body []byte) (PaymentEvent, error)
}

// ---------- delivery ----------

type Stop struct {
	ShopID     string
	SuborderID string
	Address    string
	Location   *domain.GeoPoint
}

type DeliveryQuote struct {
	Available  bool
	Fee        int64
	Currency   string
	DistanceKm float64
	ETA        time.Duration
	Zone       string
}

type DeliveryBooking struct {
	ProviderRef       string
	TrackingAvailable bool
}

type DeliveryTracking struct {
	Status          string
	ETA             *time.Time
	CourierLocation *domain.GeoPoint
	Route           []domain.GeoPoint
}

// DeliveryEvent is a verified partner callback.
type DeliveryEvent struct {
	EventID     string
	Type        string // courier.assigned | stop.collected | out_for_delivery | delivered | cod.collected | failed
	ProviderRef string
	SuborderID  string // for stop.collected
	Amount      int64  // for cod.collected
	Location    *domain.GeoPoint
	ETA         *time.Time
}

type Delivery interface {
	Name() string
	Quote(ctx context.Context, stops []Stop, dropoff domain.GeoPoint, currency string) (DeliveryQuote, error)
	Book(ctx context.Context, orderID string, stops []Stop, dropoff domain.Address, codAmount int64) (DeliveryBooking, error)
	// Dispatch asks the courier to start collecting — only after every suborder is Ready (FR-4.8).
	Dispatch(ctx context.Context, providerRef string) error
	Cancel(ctx context.Context, providerRef string) error
	Track(ctx context.Context, providerRef string) (DeliveryTracking, error)
	ParseWebhook(signature string, body []byte) (DeliveryEvent, error)
}

// ---------- maps ----------

type Maps interface {
	Name() string
	DistanceKm(a, b domain.GeoPoint) float64
	// RouteURL opens directions to a shop in the user's map app (FR-2.5).
	RouteURL(to domain.GeoPoint) string
}

// ---------- notifications ----------

type PushMessage struct {
	Tokens []string
	Title  string
	Body   string
	Data   map[string]string
}

type Push interface {
	Name() string
	Send(ctx context.Context, m PushMessage) error
}

type Email struct {
	To      string
	Subject string
	Text    string
}

type Mailer interface {
	Name() string
	Send(ctx context.Context, e Email) error
}

// ---------- storage ----------

type Storage interface {
	Name() string
	Put(ctx context.Context, key string, r io.Reader, mime string) error
	Open(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, key string) error
}

// ---------- FX ----------

type FX interface {
	Name() string
	// Rates returns units of each currency per 1 unit of base.
	Rates(ctx context.Context, base string) (map[string]float64, time.Time, error)
}
