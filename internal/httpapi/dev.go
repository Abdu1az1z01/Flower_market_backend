package httpapi

import (
	"fmt"
	"html"
	"net/http"

	"github.com/Abdu1az1z01/flower_market_backend/internal/adapters"
	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/security"
)

// devRoutes simulate the TBD providers so the whole flow can be tried end to end:
// a hosted checkout page, provider webhooks, courier progress and an email outbox.
// They are disabled in production (ENABLE_DEV_ROUTES=false).
func (s *Server) devRoutes() {
	secret := s.cfg.WebhookSecret

	s.mux.HandleFunc("GET /dev/mock/checkout/{paymentId}", func(w http.ResponseWriter, r *http.Request) {
		p, err := s.svc.PaymentByID(r.Context(), r.PathValue("paymentId"))
		if err != nil {
			writeErr(w, r, s.log, domain.ErrNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'")
		fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Mock checkout</title>
<style>body{font-family:system-ui;background:#FBF7F4;color:#1E2A24;display:grid;place-items:center;min-height:100vh;margin:0}
.c{background:#fff;border:1px solid #EADFDA;border-radius:16px;padding:28px;max-width:360px;width:90%%}button{width:100%%;padding:14px;border-radius:999px;border:0;font-size:16px;margin-top:10px;cursor:pointer}
.ok{background:#24463A;color:#fff}.no{background:#F7E6E3;color:#B05A66}</style></head><body><div class="c">
<h2>Mock payment provider</h2><p>Amount: <b>%s</b><br>Status: %s</p><p style="color:#6E7672;font-size:13px">The real provider is TBD. No card data reaches the marketplace.</p>
<form method="post" action="/dev/mock/checkout/%s/succeed"><button class="ok">Pay</button></form>
<form method="post" action="/dev/mock/checkout/%s/fail"><button class="no">Decline</button></form></div></body></html>`,
			html.EscapeString(fmt.Sprintf("%s %d.%02d", p.Currency, p.Amount/100, p.Amount%100)), html.EscapeString(p.Status), html.EscapeString(p.ID), html.EscapeString(p.ID))
	})

	payEvent := func(w http.ResponseWriter, r *http.Request, typ string) {
		p, err := s.svc.PaymentByID(r.Context(), r.PathValue("paymentId"))
		if err != nil {
			writeErr(w, r, s.log, domain.ErrNotFound)
			return
		}
		ev := adapters.PaymentEvent{EventID: "evt_" + security.RandomToken(8), Type: typ, ProviderRef: p.ProviderRef}
		if typ == "refund.succeeded" && len(p.Refunds) > 0 {
			ev.RefundRef = p.Refunds[len(p.Refunds)-1].ProviderRef
		}
		body, sig := adapters.SignedPaymentEvent(secret, ev)
		if err := s.svc.HandlePaymentWebhook(r.Context(), sig, body); err != nil {
			writeErr(w, r, s.log, err)
			return
		}
		if r.Header.Get("Accept") == "application/json" || r.URL.Query().Get("json") == "1" {
			writeJSON(w, 200, map[string]string{"event": typ, "paymentId": p.ID})
			return
		}
		ret := s.cfg.WebURL + "/orders/" + p.OrderID
		if p.Purpose == domain.PaymentForCustomOrder {
			ret = s.cfg.WebURL + "/custom-orders/" + p.OrderID
		}
		http.Redirect(w, r, ret, http.StatusSeeOther)
	}
	s.mux.HandleFunc("POST /dev/mock/checkout/{paymentId}/succeed", func(w http.ResponseWriter, r *http.Request) { payEvent(w, r, "payment.succeeded") })
	s.mux.HandleFunc("POST /dev/mock/checkout/{paymentId}/fail", func(w http.ResponseWriter, r *http.Request) { payEvent(w, r, "payment.failed") })
	s.mux.HandleFunc("POST /dev/mock/payments/{paymentId}/refund-succeeded", func(w http.ResponseWriter, r *http.Request) { payEvent(w, r, "refund.succeeded") })

	// courier simulation: assign | collect | out | deliver | cod
	s.mux.HandleFunc("POST /dev/mock/orders/{orderId}/delivery/{step}", func(w http.ResponseWriter, r *http.Request) {
		d, err := s.svc.DeliveryRefOf(r.Context(), r.PathValue("orderId"))
		if err != nil {
			writeErr(w, r, s.log, domain.ErrNotFound)
			return
		}
		send := func(ev adapters.DeliveryEvent) error {
			ev.EventID, ev.ProviderRef = "dev_"+security.RandomToken(8), d.ProviderRef
			body, sig := adapters.SignedDeliveryEvent(secret, ev)
			return s.svc.HandleDeliveryWebhook(r.Context(), sig, body)
		}
		var err2 error
		switch r.PathValue("step") {
		case "assign":
			err2 = send(adapters.DeliveryEvent{Type: "courier.assigned", Location: d.Dropoff.Lat2Geo()})
		case "collect":
			for _, st := range d.Stops {
				if st.CollectedAt == nil {
					if err2 = send(adapters.DeliveryEvent{Type: "stop.collected", SuborderID: st.SuborderID, Location: st.Location}); err2 != nil {
						break
					}
				}
			}
		case "out":
			err2 = send(adapters.DeliveryEvent{Type: "out_for_delivery"})
		case "deliver":
			err2 = send(adapters.DeliveryEvent{Type: "delivered"})
		case "cod":
			err2 = send(adapters.DeliveryEvent{Type: "cod.collected", Amount: d.CODAmount})
		default:
			err2 = domain.Validation(map[string]string{"step": "assign | collect | out | deliver | cod"})
		}
		if err2 != nil {
			writeErr(w, r, s.log, err2)
			return
		}
		writeJSON(w, 200, map[string]string{"ok": "true"})
	})

	s.mux.HandleFunc("GET /dev/mock/outbox", func(w http.ResponseWriter, r *http.Request) {
		emails, pushes := s.outbox.Snapshot()
		writeJSON(w, 200, map[string]any{"emails": emails, "pushes": len(pushes)})
	})
}
