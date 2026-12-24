package service

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Abdu1az1z01/flower_market_backend/internal/adapters"
	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/repository"
)

// ---------- Checkout (FR-4.1–4.10, FR-5.1–5.3, SAD §6.2–6.4) ----------

type PickupSlotInput struct {
	ShopID string    `json:"shopId"`
	From   time.Time `json:"from"`
	To     time.Time `json:"to"` // optional, default From + 30 min
}

type CheckoutInput struct {
	Method         string             `json:"method"` // delivery | pickup — one for the whole order (FR-4.5)
	Recipient      domain.Recipient   `json:"recipient"`
	AddressID      string             `json:"addressId"` // saved address, or
	Address        *AddressInput      `json:"address"`   // a new one
	DeliveryWindow *domain.TimeWindow `json:"deliveryWindow"`
	PickupSlots    []PickupSlotInput  `json:"pickupSlots"`   // one per shop (FR-4.6)
	PaymentMethod  string             `json:"paymentMethod"` // card | cod
	Comment        string             `json:"comment"`
	CardMessage    string             `json:"cardMessage"`
}

type QuoteShop struct {
	ShopID       string                `json:"shopId"`
	ShopName     string                `json:"shopName"`
	Subtotal     int64                 `json:"subtotal"`
	ItemCount    int                   `json:"itemCount"`
	OpeningHours []domain.OpeningHours `json:"openingHours"`
	TimeZone     string                `json:"timeZone"`
	Address      string                `json:"address"`
}

type QuoteView struct {
	Method            string      `json:"method"`
	Shops             []QuoteShop `json:"shops"`
	Subtotal          int64       `json:"subtotal"`
	DeliveryFee       int64       `json:"deliveryFee"` // one fee for the combined route (FR-4.9)
	Total             int64       `json:"total"`
	Currency          string      `json:"currency"` // charge currency
	TaxIncluded       bool        `json:"taxIncluded"`
	DeliveryAvailable bool        `json:"deliveryAvailable"`
	DeliveryZone      string      `json:"deliveryZone,omitempty"`
	DistanceKm        float64     `json:"distanceKm,omitempty"`
	ETAMinutes        int         `json:"etaMinutes,omitempty"`
	PaymentMethods    []string    `json:"paymentMethods"`
}

type preparedCheckout struct {
	cart   *domain.Cart
	shops  map[string]*domain.Shop
	order  []string // shop ids in cart order
	lines  map[string][]domain.SuborderItem
	subtot map[string]int64
	total  int64
	addr   *domain.Address
	quote  adapters.DeliveryQuote
}

func (s *Service) prepareCheckout(ctx context.Context, a *Actor, in *CheckoutInput, requireAll bool) (*preparedCheckout, error) {
	if err := requireShopper(a); err != nil {
		return nil, err
	}
	if in.Method != domain.MethodDelivery && in.Method != domain.MethodPickup {
		return nil, domain.Validation(map[string]string{"method": "invalid"})
	}
	cart, err := s.loadCart(ctx, a.UserID)
	if err != nil {
		return nil, err
	}
	if len(cart.Items) == 0 {
		return nil, domain.ErrCartEmpty
	}
	pc := &preparedCheckout{cart: cart, shops: map[string]*domain.Shop{}, lines: map[string][]domain.SuborderItem{}, subtot: map[string]int64{}}
	for _, it := range cart.Items {
		// own-shop purchase is rejected before any order or payment exists (SAD §6.2)
		p, v, err := s.checkItem(ctx, a, it.ProductID, it.VariantID)
		if err != nil {
			if err == domain.ErrOwnShop {
				return nil, domain.ErrOwnShop
			}
			return nil, domain.ErrCartInvalid
		}
		sh, ok := pc.shops[p.ShopID]
		if !ok {
			sh, err = s.r.Shops.Get(ctx, p.ShopID)
			if err != nil || sh.Status != domain.ShopActive {
				return nil, domain.ErrCartInvalid
			}
			if sh.OwnerID == a.UserID {
				return nil, domain.ErrOwnShop
			}
			pc.shops[p.ShopID] = sh
			pc.order = append(pc.order, p.ShopID)
		}
		final := domain.EffectivePrice(v.Price, p.DiscountPercent)
		line := domain.SuborderItem{ProductID: p.ID, VariantID: v.ID, ProductName: p.Name, VariantName: v.Name, Size: v.Size,
			UnitPrice: v.Price, DiscountPercent: p.DiscountPercent, FinalUnitPrice: final, Quantity: it.Quantity, LineTotal: final * int64(it.Quantity)}
		if len(p.ImageKeys) > 0 {
			line.ImageKey = p.ImageKeys[0]
		}
		pc.lines[p.ShopID] = append(pc.lines[p.ShopID], line)
		pc.subtot[p.ShopID] += line.LineTotal
		pc.total += line.LineTotal
	}
	if in.Method == domain.MethodDelivery {
		addr, err := s.resolveAddress(ctx, a, in)
		if err != nil {
			if requireAll {
				return nil, err
			}
		} else {
			pc.addr = addr
			stops := make([]adapters.Stop, 0, len(pc.order))
			for _, id := range pc.order {
				sh := pc.shops[id]
				stops = append(stops, adapters.Stop{ShopID: id, Address: sh.Address, Location: sh.Location})
			}
			q, err := s.Delivery.Quote(ctx, stops, domain.GeoPoint{Lat: *addr.Lat, Lng: *addr.Lng}, s.Cfg.BaseCurrency)
			if err != nil {
				return nil, err
			}
			pc.quote = q
		}
	}
	return pc, nil
}

func (s *Service) resolveAddress(ctx context.Context, a *Actor, in *CheckoutInput) (*domain.Address, error) {
	var addr domain.Address
	if in.AddressID != "" {
		u, err := s.r.Users.Get(ctx, a.UserID)
		if err != nil {
			return nil, err
		}
		found := false
		for _, ad := range u.Addresses {
			if ad.ID == in.AddressID {
				addr, found = ad, true
			}
		}
		if !found {
			return nil, domain.Validation(map[string]string{"addressId": "not_found"})
		}
	} else if in.Address != nil {
		ad, err := in.Address.toAddress(repository.NewID())
		if err != nil {
			return nil, err
		}
		addr = ad
	} else {
		return nil, domain.Validation(map[string]string{"address": "required"})
	}
	if addr.Lat == nil || addr.Lng == nil {
		return nil, domain.Validation(map[string]string{"address": "location_required"})
	}
	return &addr, nil
}

func (s *Service) paymentMethods(method string) []string {
	if method == domain.MethodDelivery || s.Cfg.AllowCODForPickup {
		return []string{domain.PayCard, domain.PayCOD}
	}
	return []string{domain.PayCard} // COD for pickup is TBD-02 → off by default
}

// Quote shows the total and the delivery fee before ordering (US-B5).
func (s *Service) Quote(ctx context.Context, a *Actor, in CheckoutInput) (*QuoteView, error) {
	pc, err := s.prepareCheckout(ctx, a, &in, false)
	if err != nil {
		return nil, err
	}
	q := &QuoteView{Method: in.Method, Subtotal: pc.total, Currency: s.Cfg.BaseCurrency, TaxIncluded: true, PaymentMethods: s.paymentMethods(in.Method), Shops: []QuoteShop{}}
	for _, id := range pc.order {
		sh := pc.shops[id]
		n := 0
		for _, l := range pc.lines[id] {
			n += l.Quantity
		}
		q.Shops = append(q.Shops, QuoteShop{ShopID: id, ShopName: sh.Name, Subtotal: pc.subtot[id], ItemCount: n, OpeningHours: sh.OpeningHours, TimeZone: sh.TimeZone, Address: sh.Address})
	}
	if in.Method == domain.MethodDelivery && pc.addr != nil {
		q.DeliveryAvailable = pc.quote.Available
		if pc.quote.Available {
			q.DeliveryFee, q.DeliveryZone, q.DistanceKm, q.ETAMinutes = pc.quote.Fee, pc.quote.Zone, pc.quote.DistanceKm, int(pc.quote.ETA.Minutes())
		}
	}
	q.Total = q.Subtotal + q.DeliveryFee // prices include tax; nothing added on top (FR-5.11)
	return q, nil
}

// validateSlot: within the shop's opening hours, in the future, inside the horizon (FR-4.6).
func (s *Service) validateSlot(sh *domain.Shop, from, to time.Time) bool {
	now := s.now()
	if !from.After(now.Add(15*time.Minute)) || from.After(now.AddDate(0, 0, s.Cfg.PickupHorizonDays)) || !to.After(from) || to.Sub(from) > 4*time.Hour {
		return false
	}
	loc, err := time.LoadLocation(sh.TimeZone)
	if err != nil {
		loc = time.UTC
	}
	lf, lt := from.In(loc), to.In(loc)
	if lf.YearDay() != lt.YearDay() {
		return false
	}
	for _, h := range sh.OpeningHours {
		if h.Day == int(lf.Weekday()) {
			return !h.Closed && lf.Format("15:04") >= h.Open && lt.Format("15:04") <= h.Close
		}
	}
	return false
}

// PlaceOrder creates one Master Order and one Suborder per shop (FR-4.2). A repeated
// request with the same Idempotency-Key returns the first order (US-B13 #3).
func (s *Service) PlaceOrder(ctx context.Context, a *Actor, in CheckoutInput, idemKey string) (*OrderView, error) {
	if err := requireShopper(a); err != nil {
		return nil, err
	}
	idemKey = clean(idemKey, 100)
	if idemKey != "" {
		if o, err := s.r.Orders.FindOne(ctx, bson.M{"customerId": a.UserID, "idempotencyKey": idemKey}); err == nil {
			return s.orderView(ctx, a, o, false)
		}
	}
	pc, err := s.prepareCheckout(ctx, a, &in, true)
	if err != nil {
		return nil, err
	}
	fe := fieldErrs{}
	in.Recipient.Name = clean(in.Recipient.Name, 80)
	in.Recipient.Phone = normPhone(in.Recipient.Phone)
	if in.Method == domain.MethodDelivery {
		if in.Recipient.Name == "" {
			fe.add("recipient.name", "required")
		}
		if !validPhone(in.Recipient.Phone) {
			fe.add("recipient.phone", "invalid_phone")
		}
		if in.DeliveryWindow != nil && (!in.DeliveryWindow.From.After(s.now()) || !in.DeliveryWindow.To.After(in.DeliveryWindow.From)) {
			fe.add("deliveryWindow", "invalid")
		}
	} else if in.Recipient.Name == "" || in.Recipient.Phone == "" {
		u, _ := s.r.Users.Get(ctx, a.UserID)
		if u != nil {
			if in.Recipient.Name == "" {
				in.Recipient.Name = fullName(u)
			}
			if in.Recipient.Phone == "" {
				in.Recipient.Phone = u.Phone
			}
		}
	}
	if !contains(s.paymentMethods(in.Method), in.PaymentMethod) {
		fe.add("paymentMethod", "not_allowed")
	}
	slots := map[string]*domain.TimeWindow{}
	if in.Method == domain.MethodPickup {
		for _, sl := range in.PickupSlots {
			if sl.To.IsZero() {
				sl.To = sl.From.Add(30 * time.Minute)
			}
			slots[sl.ShopID] = &domain.TimeWindow{From: sl.From.UTC().Truncate(time.Minute), To: sl.To.UTC().Truncate(time.Minute)}
		}
		for _, id := range pc.order {
			w, ok := slots[id]
			if !ok {
				fe.add("pickupSlots", "missing_shop:"+id)
				continue
			}
			if !s.validateSlot(pc.shops[id], w.From, w.To) {
				return nil, domain.ErrPickupSlot
			}
		}
	}
	if err := fe.err(); err != nil {
		return nil, err
	}
	if in.Method == domain.MethodDelivery && !pc.quote.Available {
		return nil, domain.ErrNoDeliveryZone // US-B5 #3
	}

	now := s.now()
	order := domain.Order{ID: repository.NewID(), Number: s.number("FS"), CustomerID: a.UserID, IdempotencyKey: idemKey, Method: in.Method,
		Recipient: in.Recipient, Comment: clean(in.Comment, 500), CardMessage: clean(in.CardMessage, 300), Currency: s.Cfg.BaseCurrency,
		Subtotal: pc.total, PaymentMethod: in.PaymentMethod, ShopIDs: pc.order, CreatedAt: now, UpdatedAt: now}
	if in.Method == domain.MethodDelivery {
		order.Address, order.DeliveryWindow, order.DeliveryFee = pc.addr, in.DeliveryWindow, pc.quote.Fee
	}
	order.Total = order.Subtotal + order.DeliveryFee
	confirmed := in.PaymentMethod == domain.PayCOD
	if confirmed {
		order.Status, order.PaymentStatus, order.ConfirmedAt = domain.OrderConfirmed, domain.PaymentAwaitingCash, &now
	} else {
		order.Status, order.PaymentStatus = domain.OrderPending, domain.PaymentPending
	}
	subs := make([]domain.Suborder, 0, len(pc.order))
	for i, id := range pc.order {
		sh := pc.shops[id]
		so := domain.Suborder{ID: repository.NewID(), Number: fmt.Sprintf("SO-%s-%d", order.Number[3:], i+1), MasterOrderID: order.ID, OrderNumber: order.Number,
			CustomerID: a.UserID, ShopID: id, SellerID: sh.OwnerID, ShopName: sh.Name, Method: in.Method, Items: pc.lines[id], Subtotal: pc.subtot[id],
			PickupSlot: slots[id], Status: domain.SubPending, VisibleToSeller: confirmed,
			History: []domain.StatusChange{{Status: domain.SubPending, By: a.UserID, At: now}}, CreatedAt: now, UpdatedAt: now}
		subs = append(subs, so)
		order.SuborderIDs = append(order.SuborderIDs, so.ID)
	}

	// external calls first (they can't join a DB transaction); compensate on failure
	var delivery *domain.Delivery
	if in.Method == domain.MethodDelivery {
		stops := make([]adapters.Stop, len(subs))
		dstops := make([]domain.DeliveryStop, len(subs))
		for i, so := range subs {
			sh := pc.shops[so.ShopID]
			stops[i] = adapters.Stop{ShopID: so.ShopID, SuborderID: so.ID, Address: sh.Address, Location: sh.Location}
			dstops[i] = domain.DeliveryStop{ShopID: so.ShopID, SuborderID: so.ID, Address: sh.Address, Location: sh.Location}
		}
		cod := int64(0)
		if confirmed {
			cod = order.Total
		}
		b, err := s.Delivery.Book(ctx, order.ID, stops, *pc.addr, cod)
		if err != nil {
			s.Log.Error("delivery booking failed", "err", err)
			return nil, domain.Errf(502, "delivery_provider_error", "The delivery partner is unavailable, try again")
		}
		eta := now.Add(pc.quote.ETA)
		delivery = &domain.Delivery{ID: repository.NewID(), MasterOrderID: order.ID, Provider: s.Delivery.Name(), ProviderRef: b.ProviderRef, Status: domain.DeliveryBooked,
			Fee: pc.quote.Fee, Currency: order.Currency, DistanceKm: pc.quote.DistanceKm, Stops: dstops, Dropoff: *pc.addr, ETA: &eta,
			TrackingAvailable: b.TrackingAvailable, CODAmount: cod, ProcessedEvents: []string{}, CreatedAt: now, UpdatedAt: now}
		order.DeliveryID = delivery.ID
	}
	pay := domain.Payment{ID: repository.NewID(), Purpose: domain.PaymentForOrder, OrderID: order.ID, CustomerID: a.UserID, Method: in.PaymentMethod,
		Amount: order.Total, Currency: order.Currency, Refunds: []domain.Refund{}, ProcessedEvents: []string{}, CreatedAt: now, UpdatedAt: now}
	if confirmed {
		pay.Provider, pay.Status = "courier", domain.PaymentAwaitingCash
	} else {
		ps, err := s.Payments.CreatePayment(ctx, adapters.PaymentRequest{PaymentID: pay.ID, Amount: order.Total, Currency: order.Currency,
			Description: "Florist order " + order.Number, ReturnURL: s.Cfg.WebURL + "/orders/" + order.ID})
		if err != nil {
			if delivery != nil {
				_ = s.Delivery.Cancel(ctx, delivery.ProviderRef)
			}
			s.Log.Error("payment session failed", "err", err)
			return nil, domain.Errf(502, "payment_provider_error", "The payment provider is unavailable, try again")
		}
		pay.Provider, pay.ProviderRef, pay.CheckoutURL, pay.Status = s.Payments.Name(), ps.ProviderRef, ps.CheckoutURL, domain.PaymentPending
	}
	order.PaymentID = pay.ID

	err = s.r.Store.WithTx(ctx, func(ctx context.Context) error {
		if err := s.r.Orders.Insert(ctx, &order); err != nil {
			return err
		}
		for i := range subs {
			if err := s.r.Suborders.Insert(ctx, &subs[i]); err != nil {
				return err
			}
		}
		if delivery != nil {
			if err := s.r.Deliveries.Insert(ctx, delivery); err != nil {
				return err
			}
		}
		if err := s.r.Payments.Insert(ctx, &pay); err != nil {
			return err
		}
		// the purchased lines leave the cart
		_, err := s.r.Carts.UpdateWhere(ctx, bson.M{"customerId": a.UserID}, bson.M{"$set": bson.M{"items": []domain.CartItem{}, "updatedAt": now}})
		return err
	})
	if err != nil {
		if delivery != nil {
			_ = s.Delivery.Cancel(ctx, delivery.ProviderRef)
		}
		if repository.IsDuplicate(err) && idemKey != "" { // concurrent retry with the same key
			if o, e2 := s.r.Orders.FindOne(ctx, bson.M{"customerId": a.UserID, "idempotencyKey": idemKey}); e2 == nil {
				return s.orderView(ctx, a, o, false)
			}
		}
		return nil, err
	}
	s.notify(ctx, a.UserID, NOrderPlaced, "Order placed", "Order "+order.Number+" was placed.", map[string]string{"orderId": order.ID})
	if confirmed {
		s.onOrderConfirmed(ctx, &order)
	}
	o, err := s.r.Orders.Get(ctx, order.ID)
	if err != nil {
		return nil, err
	}
	return s.orderView(ctx, a, o, false)
}

// onOrderConfirmed runs once an order is paid (online) or placed with COD: suborders
// become visible to florists, florists are notified (US-S4), chats open, popularity counts.
func (s *Service) onOrderConfirmed(ctx context.Context, o *domain.Order) {
	subs, err := s.r.SubordersOf(ctx, o.ID)
	if err != nil {
		return
	}
	for _, so := range subs {
		if so.Status == domain.SubCancelled {
			continue
		}
		_ = s.r.Suborders.Update(ctx, so.ID, bson.M{"$set": bson.M{"visibleToSeller": true, "updatedAt": s.now()}})
		conv, err := s.ensureConversation(ctx, domain.ConvOrder, so.ID, o.CustomerID, so.SellerID, so.ShopID, "Order "+so.Number)
		if err == nil {
			_ = s.r.Suborders.Update(ctx, so.ID, bson.M{"$set": bson.M{"conversationId": conv.ID}})
		}
		n := 0
		for _, it := range so.Items {
			n += it.Quantity
			_ = s.r.Products.Update(ctx, it.ProductID, bson.M{"$inc": bson.M{"soldCount": it.Quantity}})
		}
		s.notify(ctx, so.SellerID, NNewSuborder, "New order", fmt.Sprintf("Suborder %s · %d item(s)", so.Number, n), map[string]string{"suborderId": so.ID})
	}
}
