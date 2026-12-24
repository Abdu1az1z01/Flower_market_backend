package adapters

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/security"
)

// ===================== payments (mock) =====================

// MockPayments simulates a hosted-checkout provider. Webhooks are JSON signed with
// HMAC-SHA256 (header X-Signature), exactly like a real integration would verify them.
type MockPayments struct {
	Secret  string
	BaseURL string // API public URL, used for the simulated checkout page
}

func (m *MockPayments) Name() string { return "mock" }

func (m *MockPayments) CreatePayment(_ context.Context, r PaymentRequest) (PaymentSession, error) {
	ref := "mockpay_" + security.RandomToken(8)
	return PaymentSession{ProviderRef: ref, CheckoutURL: fmt.Sprintf("%s/dev/mock/checkout/%s", m.BaseURL, r.PaymentID)}, nil
}

func (m *MockPayments) Refund(_ context.Context, providerRef string, amount int64, _ string) (RefundResult, error) {
	if providerRef == "" || amount <= 0 {
		return RefundResult{}, errors.New("mock payments: bad refund")
	}
	return RefundResult{ProviderRef: "mockrefund_" + security.RandomToken(8)}, nil
}

func (m *MockPayments) ParseWebhook(sig string, body []byte) (PaymentEvent, error) {
	if !strings.EqualFold(sig, security.HMACHex(m.Secret, body)) {
		return PaymentEvent{}, errors.New("bad signature")
	}
	var e PaymentEvent
	err := json.Unmarshal(body, &e)
	return e, err
}

// SignedPaymentEvent builds a signed webhook body (dev routes and tests).
func SignedPaymentEvent(secret string, e PaymentEvent) ([]byte, string) {
	b, _ := json.Marshal(e)
	return b, security.HMACHex(secret, b)
}

// ===================== delivery (mock) =====================

// Zone is a circular service area of the delivery partner (FR-4.10).
type Zone struct {
	Name     string
	Center   domain.GeoPoint
	RadiusKm float64
}

// ParseZones reads "Name:lat,lng,radiusKm;…".
func ParseZones(s string) []Zone {
	var out []Zone
	for _, part := range strings.Split(s, ";") {
		name, rest, ok := strings.Cut(strings.TrimSpace(part), ":")
		if !ok {
			continue
		}
		f := strings.Split(rest, ",")
		if len(f) != 3 {
			continue
		}
		lat, e1 := strconv.ParseFloat(strings.TrimSpace(f[0]), 64)
		lng, e2 := strconv.ParseFloat(strings.TrimSpace(f[1]), 64)
		r, e3 := strconv.ParseFloat(strings.TrimSpace(f[2]), 64)
		if e1 == nil && e2 == nil && e3 == nil {
			out = append(out, Zone{Name: name, Center: domain.GeoPoint{Lat: lat, Lng: lng}, RadiusKm: r})
		}
	}
	return out
}

// MockDelivery prices one combined route: base fee + per km + per extra shop (FR-4.9).
type MockDelivery struct {
	Secret       string
	Zones        []Zone
	BaseFee      int64 // minor units
	PerKm        int64
	PerExtraShop int64
	mu           sync.Mutex
	jobs         map[string]*mockJob
}

type mockJob struct {
	status  string
	stops   []Stop
	dropoff domain.Address
	eta     time.Time
}

func NewMockDelivery(secret string, zones []Zone) *MockDelivery {
	return &MockDelivery{Secret: secret, Zones: zones, BaseFee: 500, PerKm: 60, PerExtraShop: 200, jobs: map[string]*mockJob{}}
}

func (m *MockDelivery) Name() string { return "mock" }

func (m *MockDelivery) zoneOf(p domain.GeoPoint) *Zone {
	for i := range m.Zones {
		if Haversine(p, m.Zones[i].Center) <= m.Zones[i].RadiusKm {
			return &m.Zones[i]
		}
	}
	return nil
}

func (m *MockDelivery) Quote(_ context.Context, stops []Stop, dropoff domain.GeoPoint, currency string) (DeliveryQuote, error) {
	z := m.zoneOf(dropoff)
	if z == nil {
		return DeliveryQuote{Available: false}, nil
	}
	// route: shops in given order, then the customer
	dist := 0.0
	var prev *domain.GeoPoint
	for _, s := range stops {
		if s.Location == nil || m.zoneOf(*s.Location) == nil {
			return DeliveryQuote{Available: false}, nil
		}
		if prev != nil {
			dist += Haversine(*prev, *s.Location)
		}
		prev = s.Location
	}
	if prev != nil {
		dist += Haversine(*prev, dropoff)
	}
	fee := m.BaseFee + int64(math.Round(dist))*m.PerKm + int64(max(0, len(stops)-1))*m.PerExtraShop
	eta := time.Duration(30+int(dist*3)+10*len(stops)) * time.Minute
	return DeliveryQuote{Available: true, Fee: fee, Currency: currency, DistanceKm: math.Round(dist*10) / 10, ETA: eta, Zone: z.Name}, nil
}

func (m *MockDelivery) Book(_ context.Context, orderID string, stops []Stop, dropoff domain.Address, _ int64) (DeliveryBooking, error) {
	ref := "mockdel_" + security.RandomToken(8)
	m.mu.Lock()
	m.jobs[ref] = &mockJob{status: domain.DeliveryBooked, stops: stops, dropoff: dropoff}
	m.mu.Unlock()
	return DeliveryBooking{ProviderRef: ref, TrackingAvailable: true}, nil
}

func (m *MockDelivery) Dispatch(_ context.Context, ref string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[ref]
	if !ok {
		j = &mockJob{}
		m.jobs[ref] = j
	}
	j.status = domain.DeliveryCourierAssigned
	j.eta = time.Now().Add(45 * time.Minute)
	return nil
}

func (m *MockDelivery) Cancel(_ context.Context, ref string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if j, ok := m.jobs[ref]; ok {
		j.status = domain.DeliveryCancelled
	}
	return nil
}

func (m *MockDelivery) Track(_ context.Context, ref string) (DeliveryTracking, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[ref]
	if !ok {
		return DeliveryTracking{}, errors.New("unknown delivery")
	}
	t := DeliveryTracking{Status: j.status}
	if !j.eta.IsZero() {
		eta := j.eta
		t.ETA = &eta
	}
	return t, nil
}

func (m *MockDelivery) ParseWebhook(sig string, body []byte) (DeliveryEvent, error) {
	if !strings.EqualFold(sig, security.HMACHex(m.Secret, body)) {
		return DeliveryEvent{}, errors.New("bad signature")
	}
	var e DeliveryEvent
	err := json.Unmarshal(body, &e)
	return e, err
}

// SignedDeliveryEvent builds a signed webhook body (dev routes and tests).
func SignedDeliveryEvent(secret string, e DeliveryEvent) ([]byte, string) {
	b, _ := json.Marshal(e)
	return b, security.HMACHex(secret, b)
}

// ===================== maps =====================

// Haversine distance in km.
func Haversine(a, b domain.GeoPoint) float64 {
	const r = 6371.0
	la1, la2 := a.Lat*math.Pi/180, b.Lat*math.Pi/180
	dLat := la2 - la1
	dLng := (b.Lng - a.Lng) * math.Pi / 180
	h := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(la1)*math.Cos(la2)*math.Sin(dLng/2)*math.Sin(dLng/2)
	return 2 * r * math.Asin(math.Min(1, math.Sqrt(h)))
}

// HaversineMaps computes straight-line distances; the map tiles provider is chosen in the clients (TBD).
type HaversineMaps struct{}

func (HaversineMaps) Name() string                            { return "haversine" }
func (HaversineMaps) DistanceKm(a, b domain.GeoPoint) float64 { return Haversine(a, b) }
func (HaversineMaps) RouteURL(to domain.GeoPoint) string {
	return fmt.Sprintf("geo:%.6f,%.6f?q=%.6f,%.6f", to.Lat, to.Lng, to.Lat, to.Lng)
}

// ===================== push & email (log + outbox) =====================

// Outbox keeps the last messages for the dev routes (/dev/mock/outbox), so the
// password reset link can be opened without a real email provider.
type Outbox struct {
	mu     sync.Mutex
	Emails []Email
	Pushes []PushMessage
}

func (o *Outbox) addEmail(e Email) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.Emails = append(o.Emails, e)
	if len(o.Emails) > 100 {
		o.Emails = o.Emails[1:]
	}
}

func (o *Outbox) addPush(p PushMessage) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.Pushes = append(o.Pushes, p)
	if len(o.Pushes) > 200 {
		o.Pushes = o.Pushes[1:]
	}
}

// Snapshot returns copies of the stored messages.
func (o *Outbox) Snapshot() ([]Email, []PushMessage) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]Email(nil), o.Emails...), append([]PushMessage(nil), o.Pushes...)
}

type LogMailer struct {
	Log    *slog.Logger
	Outbox *Outbox
}

func (l *LogMailer) Name() string { return "log" }
func (l *LogMailer) Send(_ context.Context, e Email) error {
	l.Log.Info("email (log provider)", "to", e.To, "subject", e.Subject)
	if l.Outbox != nil {
		l.Outbox.addEmail(e)
	}
	return nil
}

type LogPush struct {
	Log    *slog.Logger
	Outbox *Outbox
}

func (l *LogPush) Name() string { return "log" }
func (l *LogPush) Send(_ context.Context, m PushMessage) error {
	l.Log.Debug("push (log provider)", "tokens", len(m.Tokens), "title", m.Title)
	if l.Outbox != nil {
		l.Outbox.addPush(m)
	}
	return nil
}

// ===================== storage =====================

// LocalStorage keeps files on disk (dev). Production uses a private object store (TBD).
type LocalStorage struct{ Dir string }

func (l *LocalStorage) Name() string { return "local" }

func (l *LocalStorage) path(key string) (string, error) {
	clean := filepath.Clean("/" + key)
	if strings.Contains(key, "..") {
		return "", errors.New("bad key")
	}
	return filepath.Join(l.Dir, clean), nil
}

func (l *LocalStorage) Put(_ context.Context, key string, r io.Reader, _ string) error {
	p, err := l.path(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(f, r)
	return err
}

func (l *LocalStorage) Open(_ context.Context, key string) (io.ReadCloser, error) {
	p, err := l.path(key)
	if err != nil {
		return nil, err
	}
	return os.Open(p)
}

func (l *LocalStorage) Delete(_ context.Context, key string) error {
	p, err := l.path(key)
	if err != nil {
		return err
	}
	return os.Remove(p)
}

// MemoryStorage is used in tests.
type MemoryStorage struct {
	mu    sync.Mutex
	files map[string][]byte
}

func NewMemoryStorage() *MemoryStorage { return &MemoryStorage{files: map[string][]byte{}} }

func (m *MemoryStorage) Name() string { return "memory" }
func (m *MemoryStorage) Put(_ context.Context, key string, r io.Reader, _ string) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.files[key] = b
	m.mu.Unlock()
	return nil
}
func (m *MemoryStorage) Open(_ context.Context, key string) (io.ReadCloser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.files[key]
	if !ok {
		return nil, os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}
func (m *MemoryStorage) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	delete(m.files, key)
	m.mu.Unlock()
	return nil
}

// ===================== FX =====================

// StaticFX returns fixed demo rates; a real FX provider is TBD (TBD-05).
type StaticFX struct{}

func (StaticFX) Name() string { return "static" }

var usdRates = map[string]float64{"USD": 1, "EUR": 0.92, "RUB": 92, "KZT": 480, "UZS": 12650, "HUF": 365, "GBP": 0.79}

func (StaticFX) Rates(_ context.Context, base string) (map[string]float64, time.Time, error) {
	b, ok := usdRates[strings.ToUpper(base)]
	if !ok {
		return nil, time.Time{}, fmt.Errorf("unknown base currency %s", base)
	}
	out := map[string]float64{}
	for k, v := range usdRates {
		out[k] = math.Round(v/b*1e6) / 1e6
	}
	return out, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), nil
}
