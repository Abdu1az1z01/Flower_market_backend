package service

import (
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Abdu1az1z01/flower_market_backend/internal/adapters"
	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/security"
)

// FR-1.1: public registration creates a Customer only; email and phone are unique.
func TestRegisterCustomerOnly(t *testing.T) {
	e := newEnv(t)
	a := e.customer("Anna")
	if len(a.Roles) != 1 || a.Roles[0] != domain.RoleCustomer {
		t.Fatalf("roles = %v", a.Roles)
	}
	_, err := e.s.Register(e.ctx, RegisterInput{FirstName: "X", LastName: "Y", Email: "ANNA@example.com", Phone: "+79990009999", Password: "Flowers123", AcceptTerms: true}, "", "")
	wantCode(t, err, "email_taken")
	u, _ := e.s.r.Users.Get(e.ctx, a.UserID)
	_, err = e.s.Register(e.ctx, RegisterInput{FirstName: "X", LastName: "Y", Email: "other@example.com", Phone: u.Phone, Password: "Flowers123", AcceptTerms: true}, "", "")
	wantCode(t, err, "phone_taken")
	_, err = e.s.Register(e.ctx, RegisterInput{FirstName: "X", Email: "bad", Password: "short"}, "", "")
	wantCode(t, err, "validation_failed")
}

// FR-1.2, FR-3.11, SAD §6.1: become a seller from Profile — same user, one shop, idempotent,
// session refreshed with the florist role; a plain customer has no seller access.
func TestBecomeSellerIdempotent(t *testing.T) {
	e := newEnv(t)
	a := e.customer("Irina")
	if _, err := e.s.MyShop(e.ctx, a); err != domain.ErrForbidden {
		t.Fatalf("customer must not reach the seller API: %v", err)
	}
	doc := e.upload(a, domain.FileDocument)
	in := BecomeSellerInput{ShopName: "Bloom", Address: "Arbat 1", City: "Moscow", Location: &domain.GeoPoint{Lat: 55.75, Lng: 37.59},
		OpeningHours: hours(), Documents: []DocumentInput{{FileID: doc, Type: "id_document"}}, AcceptTerms: true}
	res, err := e.s.BecomeSeller(e.ctx, a, in)
	e.must(err)
	if res.User.ID != a.UserID || !res.User.IsSeller || len(res.User.Roles) != 2 {
		t.Fatalf("unexpected user %+v", res.User)
	}
	// the returned token already carries the florist role — no new sign-in needed
	b, err := e.s.Authenticate(e.ctx, res.Tokens.AccessToken, "", "")
	e.must(err)
	if !b.Has(domain.RoleFlorist) || !b.Has(domain.RoleCustomer) || b.ShopID != res.Shop.ID {
		t.Fatalf("actor after onboarding: %+v", b)
	}
	again, err := e.s.BecomeSeller(e.ctx, b, in)
	e.must(err)
	if !again.AlreadySeller || again.Shop.ID != res.Shop.ID {
		t.Fatal("repeat must return the same shop")
	}
	if n, _ := e.s.r.Shops.Count(e.ctx, bson.M{"ownerId": a.UserID}); n != 1 {
		t.Fatalf("shops = %d", n)
	}
	if res.Shop.Status != domain.ShopActive {
		t.Fatal("shop must be active immediately")
	}
	// admins were notified (FR-1.3) — none exist in this env, but the florist was
	if n, _ := e.s.r.Notifications.Count(e.ctx, bson.M{"recipientId": a.UserID, "type": NSellerOnboarded}); n == 0 {
		t.Fatal("seller should be notified")
	}
	// failed validation grants nothing (US-B27 #4)
	c := e.customer("Nope")
	_, err = e.s.BecomeSeller(e.ctx, c, BecomeSellerInput{ShopName: "X"})
	wantCode(t, err, "validation_failed")
	if u, _ := e.s.r.Users.Get(e.ctx, c.UserID); u.HasRole(domain.RoleFlorist) {
		t.Fatal("role granted on failure")
	}
}

// FR-4.1, US-B29: a florist sees but can't buy their own products — cart, guest cart merge,
// checkout and custom bouquet requests are all rejected server-side.
func TestOwnShopPurchaseBlocked(t *testing.T) {
	e := newEnv(t)
	f := e.florist("Irina", 55.75, 37.59)
	other := e.florist("Max", 55.76, 37.64)
	own := e.product(f, "Own", 5000)
	theirs := e.product(other, "Theirs", 4000)

	pv, err := e.s.GetProduct(e.ctx, f, own.ID)
	e.must(err)
	if !pv.IsOwn || pv.Buyable {
		t.Fatal("own product must show the own state and not be buyable")
	}
	wantCode(t, e.add(f, own, 1), "own_shop_purchase")
	e.must(e.add(f, theirs, 1)) // buying from others works

	cart, warn, err := e.s.MergeCart(e.ctx, f, []CartItemInput{{ProductID: own.ID, VariantID: own.Variants[0].ID, Quantity: 1}})
	e.must(err)
	if len(warn) != 1 || cart.ItemCount != 1 {
		t.Fatalf("guest cart own item must be dropped: warn=%v count=%d", warn, cart.ItemCount)
	}
	// bypass attempt: write the own product straight into the cart
	c, _ := e.s.loadCart(e.ctx, f.UserID)
	c.Items = append(c.Items, domain.CartItem{ID: "x", ProductID: own.ID, VariantID: own.Variants[0].ID, ShopID: own.ShopID, Quantity: 1})
	e.must(e.s.saveCart(e.ctx, c))
	view, _ := e.s.Cart(e.ctx, f)
	if !view.HasIssues {
		t.Fatal("cart must flag the own item")
	}
	_, err = e.s.PlaceOrder(e.ctx, f, deliveryCheckout(domain.PayCOD), "k1")
	wantCode(t, err, "own_shop_purchase")
	if n, _ := e.s.r.Orders.Count(e.ctx, bson.M{}); n != 0 {
		t.Fatal("no order may be created")
	}
	_, err = e.s.CreateCustomRequest(e.ctx, f, CustomRequestInput{ShopID: f.ShopID, Notes: "x", BudgetMax: 5000})
	wantCode(t, err, "own_shop_purchase")
	// after removing the invalid line checkout works
	_, err = e.s.RemoveInvalidCartItems(e.ctx, f)
	e.must(err)
	_, err = e.s.PlaceOrder(e.ctx, f, deliveryCheckout(domain.PayCOD), "k2")
	e.must(err)
}

// Shop isolation: a florist can't edit another shop's products or see its suborders.
func TestShopIsolation(t *testing.T) {
	e := newEnv(t)
	a := e.florist("Irina", 55.75, 37.59)
	b := e.florist("Max", 55.76, 37.64)
	pb := e.product(b, "B", 3000)
	_, err := e.s.SetProductVisibility(e.ctx, a, pb.ID, false)
	if err != domain.ErrForbidden {
		t.Fatalf("want forbidden, got %v", err)
	}
	cust := e.customer("Anna")
	e.must(e.add(cust, pb, 1))
	o, err := e.s.PlaceOrder(e.ctx, cust, deliveryCheckout(domain.PayCOD), "")
	e.must(err)
	_, err = e.s.UpdateSuborderStatus(e.ctx, a, o.Suborders[0].ID, domain.SubAccepted)
	if err != domain.ErrNotFound {
		t.Fatalf("other shop's suborder must be invisible, got %v", err)
	}
	list, _ := e.s.SellerSuborders(e.ctx, a, SuborderFilter{})
	if list.Total != 0 {
		t.Fatal("florist A sees B's suborders")
	}
}

// FR-4.2–4.4, SAD §5.3, US-B13: one Master Order + one Suborder per shop, price snapshots,
// idempotent repeat.
func TestCheckoutAggregatesAndIsIdempotent(t *testing.T) {
	e := newEnv(t)
	f1 := e.florist("Irina", 55.75, 37.59)
	f2 := e.florist("Max", 55.76, 37.64)
	p1, p2 := e.product(f1, "Peony", 5000), e.product(f2, "Rose", 4000)
	c := e.customer("Anna")
	e.must(e.add(c, p1, 2))
	e.must(e.add(c, p2, 1))
	q, err := e.s.Quote(e.ctx, c, deliveryCheckout(domain.PayCOD))
	e.must(err)
	if !q.DeliveryAvailable || q.DeliveryFee <= 0 || q.Subtotal != 14000 || q.Total != q.Subtotal+q.DeliveryFee || len(q.Shops) != 2 {
		t.Fatalf("quote: %+v", q)
	}
	o, err := e.s.PlaceOrder(e.ctx, c, deliveryCheckout(domain.PayCOD), "same-key")
	e.must(err)
	if len(o.Suborders) != 2 || o.Total != q.Total || o.Status != domain.OrderConfirmed {
		t.Fatalf("order: %+v", o)
	}
	again, err := e.s.PlaceOrder(e.ctx, c, deliveryCheckout(domain.PayCOD), "same-key")
	e.must(err)
	if again.ID != o.ID {
		t.Fatal("same Idempotency-Key must return the same order")
	}
	if n, _ := e.s.r.Orders.Count(e.ctx, bson.M{"customerId": c.UserID}); n != 1 {
		t.Fatalf("orders = %d", n)
	}
	// catalog change later doesn't rewrite history
	_, err = e.s.UpdateProduct(e.ctx, f1, p1.ID, ProductInput{Name: "Renamed", Description: "x", CategoryID: e.cats[0], Images: []string{p1.Images[0].Key},
		FlowerTypes: []string{"peony"}, Variants: []VariantInput{{ID: p1.Variants[0].ID, Name: "M", Price: 99999}}})
	e.must(err)
	mine, _ := e.s.MyOrder(e.ctx, c, o.ID)
	for _, so := range mine.Suborders {
		for _, it := range so.Items {
			if it.ProductName == "Renamed" || it.UnitPrice == 99999 {
				t.Fatal("snapshot was rewritten")
			}
		}
	}
	// cart emptied
	cart, _ := e.s.Cart(e.ctx, c)
	if cart.ItemCount != 0 {
		t.Fatal("cart not cleared")
	}
	// outside the delivery zone
	e.must(e.add(c, p1, 1))
	far := deliveryCheckout(domain.PayCOD)
	la, ln := 40.0, 40.0
	far.Address.Lat, far.Address.Lng = &la, &ln
	_, err = e.s.PlaceOrder(e.ctx, c, far, "")
	wantCode(t, err, "delivery_unavailable")
}

// FR-4.7, FR-4.8, FR-5.3, ADR-04: one courier collects only after every suborder is Ready;
// delivery completes suborders, COD is confirmed by the partner event, payouts recorded.
func TestCombinedDeliveryWaitsForAllReady(t *testing.T) {
	e := newEnv(t)
	f1 := e.florist("Irina", 55.75, 37.59)
	f2 := e.florist("Max", 55.76, 37.64)
	p1, p2 := e.product(f1, "Peony", 5000), e.product(f2, "Rose", 4000)
	c := e.customer("Anna")
	e.must(e.add(c, p1, 1))
	e.must(e.add(c, p2, 1))
	o, err := e.s.PlaceOrder(e.ctx, c, deliveryCheckout(domain.PayCOD), "")
	e.must(err)
	sub := map[string]string{}
	for _, so := range o.Suborders {
		sub[so.ShopID] = so.ID
	}
	step := func(f *Actor, to string) {
		_, err := e.s.UpdateSuborderStatus(e.ctx, f, sub[f.ShopID], to)
		e.must(err)
	}
	step(f1, domain.SubAccepted)
	step(f1, domain.SubPreparing)
	step(f1, domain.SubReady)
	if st := e.order(o.ID).Status; st != domain.OrderPreparing {
		t.Fatalf("one shop ready: order %s", st)
	}
	d, _ := e.s.r.DeliveryOf(e.ctx, o.ID)
	if d.Status != domain.DeliveryBooked {
		t.Fatal("courier dispatched before every shop is ready")
	}
	err = e.deliveryEvent(o.ID, adapters.DeliveryEvent{Type: "stop.collected", SuborderID: sub[f1.ShopID]})
	wantCode(t, err, "courier_not_dispatched")
	// florists can't mark courier pickup themselves
	_, err = e.s.UpdateSuborderStatus(e.ctx, f1, sub[f1.ShopID], domain.SubPickedUp)
	wantCode(t, err, "invalid_status_transition")

	step(f2, domain.SubPreparing)
	step(f2, domain.SubReady)
	if st := e.order(o.ID).Status; st != domain.OrderReadyForPickup {
		t.Fatalf("all ready: order %s", st)
	}
	d, _ = e.s.r.DeliveryOf(e.ctx, o.ID)
	if d.Status != domain.DeliveryCourierAssigned {
		t.Fatalf("delivery %s", d.Status)
	}
	ev := adapters.DeliveryEvent{EventID: "dup-1", Type: "stop.collected", SuborderID: sub[f1.ShopID]}
	e.must(e.deliveryEvent(o.ID, ev))
	e.must(e.deliveryEvent(o.ID, ev)) // duplicate callback is ignored
	if st := e.order(o.ID).Status; st != domain.OrderOutForDelivery {
		t.Fatalf("collecting: order %s", st)
	}
	e.must(e.deliveryEvent(o.ID, adapters.DeliveryEvent{Type: "stop.collected", SuborderID: sub[f2.ShopID]}))
	e.must(e.deliveryEvent(o.ID, adapters.DeliveryEvent{Type: "delivered"}))
	fin := e.order(o.ID)
	if fin.Status != domain.OrderDelivered || fin.PaymentStatus != domain.PaymentPaid {
		t.Fatalf("final: %s / %s", fin.Status, fin.PaymentStatus)
	}
	subs, _ := e.s.r.SubordersOf(e.ctx, o.ID)
	for _, so := range subs {
		if so.Status != domain.SubCompleted {
			t.Fatalf("suborder %s", so.Status)
		}
	}
	if n, _ := e.s.r.Payouts.Count(e.ctx, bson.M{}); n != 2 {
		t.Fatalf("payouts = %d", n)
	}
	pay, _ := e.s.SellerPayouts(e.ctx, f1, 1, 10)
	if pay.Items[0].Commission != 500 || pay.Items[0].Net != 4500 {
		t.Fatalf("payout %+v", pay.Items[0])
	}
}

// FR-4.6, ADR-05: pickup slots per shop within opening hours, received per shop.
func TestPickupPerShop(t *testing.T) {
	e := newEnv(t)
	f1 := e.florist("Irina", 55.75, 37.59)
	f2 := e.florist("Max", 55.76, 37.64)
	p1, p2 := e.product(f1, "Peony", 5000), e.product(f2, "Rose", 4000)
	c := e.customer("Anna")
	e.must(e.add(c, p1, 1))
	e.must(e.add(c, p2, 1))
	q, _ := e.s.Quote(e.ctx, c, CheckoutInput{Method: domain.MethodPickup})
	if q.DeliveryFee != 0 || contains(q.PaymentMethods, domain.PayCOD) {
		t.Fatalf("pickup quote %+v", q)
	}
	night := e.clock.Add(14 * time.Hour) // 00:00 Moscow — closed
	bad := CheckoutInput{Method: domain.MethodPickup, PaymentMethod: domain.PayCard, PickupSlots: []PickupSlotInput{{ShopID: f1.ShopID, From: night}, {ShopID: f2.ShopID, From: night}}}
	_, err := e.s.PlaceOrder(e.ctx, c, bad, "")
	wantCode(t, err, "pickup_slot_invalid")
	missing := CheckoutInput{Method: domain.MethodPickup, PaymentMethod: domain.PayCard, PickupSlots: []PickupSlotInput{{ShopID: f1.ShopID, From: e.clock.Add(2 * time.Hour)}}}
	_, err = e.s.PlaceOrder(e.ctx, c, missing, "")
	wantCode(t, err, "validation_failed")
	in := CheckoutInput{Method: domain.MethodPickup, PaymentMethod: domain.PayCard, PickupSlots: []PickupSlotInput{
		{ShopID: f1.ShopID, From: e.clock.Add(2 * time.Hour)}, {ShopID: f2.ShopID, From: e.clock.Add(26 * time.Hour)}}}
	o, err := e.s.PlaceOrder(e.ctx, c, in, "")
	e.must(err)
	if o.Status != domain.OrderPending || o.DeliveryFee != 0 || o.Delivery != nil {
		t.Fatalf("pickup order %+v", o)
	}
	if o.Suborders[0].PickupSlot.From.Equal(o.Suborders[1].PickupSlot.From) {
		t.Fatal("each shop keeps its own slot")
	}
	p, _ := e.s.r.Payments.Get(e.ctx, o.Payment.ID)
	e.must(e.payEvent(p, "payment.succeeded"))
	for _, so := range o.Suborders {
		f := f1
		if so.ShopID == f2.ShopID {
			f = f2
		}
		for _, st := range []string{domain.SubAccepted, domain.SubPreparing, domain.SubReady, domain.SubPickedUp} {
			_, err := e.s.UpdateSuborderStatus(e.ctx, f, so.ID, st)
			e.must(err)
		}
		if so.ShopID == f1.ShopID {
			if st := e.order(o.ID).Status; st != domain.OrderPreparing && st != domain.OrderReadyForPickup {
				t.Fatalf("one received: %s", st)
			}
		}
	}
	if st := e.order(o.ID).Status; st != domain.OrderDelivered {
		t.Fatalf("both received: %s", st)
	}
}

// FR-5.2, FR-5.6, NFR-3.4: online payment confirms once even if the callback repeats;
// full cancellation refunds automatically, final after the provider confirms.
func TestOnlinePaymentAndRefund(t *testing.T) {
	e := newEnv(t)
	f := e.florist("Irina", 55.75, 37.59)
	p := e.product(f, "Peony", 5000)
	c := e.customer("Anna")
	e.must(e.add(c, p, 1))
	o, err := e.s.PlaceOrder(e.ctx, c, deliveryCheckout(domain.PayCard), "")
	e.must(err)
	if o.Status != domain.OrderPending || o.Payment.CheckoutURL == "" {
		t.Fatalf("pending order %+v", o)
	}
	if l, _ := e.s.SellerSuborders(e.ctx, f, SuborderFilter{}); l.Total != 0 {
		t.Fatal("unpaid suborders must not reach the florist")
	}
	pay, _ := e.s.r.Payments.Get(e.ctx, o.Payment.ID)
	ev := adapters.PaymentEvent{EventID: "evt-same", Type: "payment.succeeded", ProviderRef: pay.ProviderRef}
	body, sig := adapters.SignedPaymentEvent("test-secret", ev)
	e.must(e.s.HandlePaymentWebhook(e.ctx, sig, body))
	e.must(e.s.HandlePaymentWebhook(e.ctx, sig, body))
	wantCode(t, e.s.HandlePaymentWebhook(e.ctx, "bad", body), "invalid_webhook")
	if st := e.order(o.ID).Status; st != domain.OrderConfirmed {
		t.Fatalf("after payment: %s", st)
	}
	prod, _ := e.s.r.Products.Get(e.ctx, p.ID)
	if prod.SoldCount != 1 {
		t.Fatalf("sold counted %d times", prod.SoldCount)
	}
	if l, _ := e.s.SellerSuborders(e.ctx, f, SuborderFilter{}); l.Total != 1 {
		t.Fatal("paid suborder must reach the florist")
	}
	_, err = e.s.UpdateSuborderStatus(e.ctx, f, o.Suborders[0].ID, domain.SubPreparing)
	e.must(err)
	// cancel after preparation started is allowed (FR-5.8)
	v, err := e.s.CancelOrder(e.ctx, c, o.ID, "changed my mind")
	e.must(err)
	if v.Status != domain.OrderCancelled || v.PaymentStatus != domain.PaymentRefundPending {
		t.Fatalf("cancel: %s / %s", v.Status, v.PaymentStatus)
	}
	pay, _ = e.s.r.Payments.Get(e.ctx, o.Payment.ID)
	e.must(e.payEvent(pay, "refund.succeeded"))
	if ps := e.order(o.ID).PaymentStatus; ps != domain.PaymentRefunded {
		t.Fatalf("refund: %s", ps)
	}
	_, err = e.s.CancelOrder(e.ctx, c, o.ID, "")
	wantCode(t, err, "cannot_cancel")
}

// FR-5.9, US-B19: florist can't fulfil → customer chooses continue or cancel everything.
func TestUnfulfillableDecision(t *testing.T) {
	e := newEnv(t)
	f1 := e.florist("Irina", 55.75, 37.59)
	f2 := e.florist("Max", 55.76, 37.64)
	p1, p2 := e.product(f1, "Peony", 5000), e.product(f2, "Rose", 4000)
	c := e.customer("Anna")
	place := func() *OrderView {
		e.must(e.add(c, p1, 1))
		e.must(e.add(c, p2, 1))
		o, err := e.s.PlaceOrder(e.ctx, c, deliveryCheckout(domain.PayCard), "")
		e.must(err)
		pay, _ := e.s.r.Payments.Get(e.ctx, o.Payment.ID)
		e.must(e.payEvent(pay, "payment.succeeded"))
		return o
	}
	so1 := func(o *OrderView) string {
		for _, so := range o.Suborders {
			if so.ShopID == f1.ShopID {
				return so.ID
			}
		}
		return ""
	}
	o := place()
	_, err := e.s.ReportUnfulfillable(e.ctx, f1, so1(o), "no peonies today")
	e.must(err)
	if e.order(o.ID).DecisionRequired == nil {
		t.Fatal("customer decision expected")
	}
	v, err := e.s.Decide(e.ctx, c, o.ID, "continue")
	e.must(err)
	if v.Status == domain.OrderCancelled || !v.RefundReviewRequired || v.Total != o.Total-5000 {
		t.Fatalf("continue: %+v", v)
	}
	// the remaining shop finishes and the courier collects only its part
	other := ""
	for _, so := range v.Suborders {
		if so.ShopID == f2.ShopID {
			other = so.ID
		}
	}
	_, err = e.s.UpdateSuborderStatus(e.ctx, f2, other, domain.SubPreparing)
	e.must(err)
	_, err = e.s.UpdateSuborderStatus(e.ctx, f2, other, domain.SubReady)
	e.must(err)
	if st := e.order(o.ID).Status; st != domain.OrderReadyForPickup {
		t.Fatalf("remaining ready: %s", st)
	}

	o2 := place()
	_, err = e.s.ReportUnfulfillable(e.ctx, f1, so1(o2), "closed")
	e.must(err)
	v2, err := e.s.Decide(e.ctx, c, o2.ID, "cancel_all")
	e.must(err)
	if v2.Status != domain.OrderCancelled || v2.PaymentStatus != domain.PaymentRefundPending {
		t.Fatalf("cancel_all: %s / %s", v2.Status, v2.PaymentStatus)
	}
}

// FR-8.6, NFR-2.6: only the customer and that florist can read or write a chat.
func TestChatPrivacy(t *testing.T) {
	e := newEnv(t)
	f := e.florist("Irina", 55.75, 37.59)
	other := e.florist("Max", 55.76, 37.64)
	c := e.customer("Anna")
	stranger := e.customer("Eve")
	req, err := e.s.CreateCustomRequest(e.ctx, c, CustomRequestInput{ShopID: f.ShopID, Notes: "pastel", BudgetMin: 3000, BudgetMax: 6000})
	e.must(err)
	photo := e.upload(c, domain.FileChat)
	_, err = e.s.SendMessage(e.ctx, c, req.ConversationID, MessageInput{Text: "hi", AttachmentIDs: []string{photo}})
	e.must(err)
	_, err = e.s.SendMessage(e.ctx, f, req.ConversationID, MessageInput{Text: "hello"})
	e.must(err)
	msgs, err := e.s.Messages(e.ctx, f, req.ConversationID, nil, 50)
	e.must(err)
	if len(msgs) < 3 || len(msgs[1].Attachments) != 1 {
		t.Fatalf("messages %+v", msgs)
	}
	for _, a := range []*Actor{stranger, other} {
		if _, err := e.s.Messages(e.ctx, a, req.ConversationID, nil, 50); err != domain.ErrChatForbidden {
			t.Fatalf("outsider read: %v", err)
		}
		if _, err := e.s.SendMessage(e.ctx, a, req.ConversationID, MessageInput{Text: "x"}); err != domain.ErrChatForbidden {
			t.Fatalf("outsider write: %v", err)
		}
	}
	// someone else's upload can't be attached
	_, err = e.s.SendMessage(e.ctx, f, req.ConversationID, MessageInput{AttachmentIDs: []string{photo}})
	wantCode(t, err, "validation_failed")
	// an admin is not a participant either
	adminID, _, err := e.s.EnsureSuperAdmin(e.ctx, "root@example.com", "Admin12345", "Root", "Admin")
	e.must(err)
	adm := &Actor{UserID: adminID, Roles: []string{domain.RoleSuperAdmin}, MFA: true}
	if _, err := e.s.Messages(e.ctx, adm, req.ConversationID, nil, 10); err != domain.ErrChatForbidden {
		t.Fatalf("admin read chat: %v", err)
	}
}

// FR-1.7, FR-1.8, FR-1.5, US-SA2/SA3: admin 2FA, 5 failures → 15-minute lock, permissions.
func TestAdminSecurity(t *testing.T) {
	e := newEnv(t)
	_, created, err := e.s.EnsureSuperAdmin(e.ctx, "root@example.com", "Admin12345", "Root", "Admin")
	e.must(err)
	if !created {
		t.Fatal("super admin not created")
	}
	if _, again, _ := e.s.EnsureSuperAdmin(e.ctx, "two@example.com", "Admin12345", "A", "B"); again {
		t.Fatal("only one super admin")
	}
	res, err := e.s.Login(e.ctx, LoginInput{Email: "root@example.com", Password: "Admin12345"}, "", "")
	e.must(err)
	if !res.TwoFactorRequired || res.Tokens != nil || res.TwoFactorSetup == nil {
		t.Fatalf("admin must get a 2FA challenge, got %+v", res)
	}
	_, err = e.s.VerifyTwoFactor(e.ctx, res.ChallengeToken, "000000", "", "")
	wantCode(t, err, "invalid_2fa_code")
	code := security.TOTPCode(res.TwoFactorSetup.Secret, e.clock)
	ok, err := e.s.VerifyTwoFactor(e.ctx, res.ChallengeToken, code, "", "")
	e.must(err)
	super, err := e.s.Authenticate(e.ctx, ok.Tokens.AccessToken, "", "")
	e.must(err)
	if !super.Can(domain.PermAudit) || ok.Home != "admin" {
		t.Fatal("super admin has every permission")
	}

	mod, err := e.s.CreateAdmin(e.ctx, super, CreateAdminInput{FirstName: "Mia", Email: "mia@example.com", Password: "Admin12345", Permissions: []string{domain.PermReports}})
	e.must(err)
	modActor := &Actor{UserID: mod.ID, Roles: []string{domain.RoleAdmin}, MFA: true, Perms: map[string]bool{domain.PermReports: true}}
	if _, err := e.s.CreateAdmin(e.ctx, modActor, CreateAdminInput{Email: "x@example.com"}); err != domain.ErrForbidden {
		t.Fatal("regular admin must not create admins")
	}
	if _, err := e.s.AdminUsers(e.ctx, modActor, AdminUserFilter{}); err != domain.ErrForbidden {
		t.Fatal("permission not checked")
	}
	if _, err := e.s.AdminReports(e.ctx, modActor, "", "", 1, 10); err != nil {
		t.Fatal(err)
	}
	// revoke → immediate (permissions are reloaded on every request)
	_, err = e.s.SetAdminPermissions(e.ctx, super, mod.ID, []string{})
	e.must(err)
	u, _ := e.s.r.Users.Get(e.ctx, mod.ID)
	t2, _ := e.s.issueTokens(e.ctx, u, true, "", "")
	fresh, err := e.s.Authenticate(e.ctx, t2.AccessToken, "", "")
	e.must(err)
	if fresh.Can(domain.PermReports) {
		t.Fatal("revoked permission still works")
	}
	// admin token without 2FA is rejected
	t3, _ := e.s.issueTokens(e.ctx, u, false, "", "")
	if _, err := e.s.Authenticate(e.ctx, t3.AccessToken, "", ""); err == nil {
		t.Fatal("admin without MFA accepted")
	}
	// lockout after 5 wrong passwords
	for i := 0; i < 4; i++ {
		_, err := e.s.Login(e.ctx, LoginInput{Email: "mia@example.com", Password: "wrong"}, "", "")
		wantCode(t, err, "invalid_credentials")
	}
	_, err = e.s.Login(e.ctx, LoginInput{Email: "mia@example.com", Password: "wrong"}, "", "")
	wantCode(t, err, "account_locked")
	_, err = e.s.Login(e.ctx, LoginInput{Email: "mia@example.com", Password: "Admin12345"}, "", "")
	wantCode(t, err, "account_locked")
	e.clock = e.clock.Add(16 * time.Minute)
	_, err = e.s.Login(e.ctx, LoginInput{Email: "mia@example.com", Password: "Admin12345"}, "", "")
	e.must(err)
	audit, _ := e.s.AuditLog(e.ctx, super, "", "admin.", 1, 50)
	if audit.Total < 2 {
		t.Fatalf("admin actions must be audited, got %d", audit.Total)
	}
}

// FR-1.10, FR-7.4: blocking revokes sessions; the blocked user can still appeal; approval restores.
func TestBlockAndAppeal(t *testing.T) {
	e := newEnv(t)
	_, _, _ = e.s.EnsureSuperAdmin(e.ctx, "root@example.com", "Admin12345", "Root", "Admin")
	su, _ := e.s.r.Users.FindOne(e.ctx, bson.M{"roles": domain.RoleSuperAdmin})
	super := &Actor{UserID: su.ID, Email: su.Email, Roles: su.Roles, MFA: true}
	c := e.customer("Anna")
	tok := e.tokenFor(c)
	login, err := e.s.Login(e.ctx, LoginInput{Email: "anna@example.com", Password: "Flowers123"}, "", "")
	e.must(err)
	_, err = e.s.BlockUser(e.ctx, super, c.UserID, "spam")
	e.must(err)
	if _, err := e.s.Authenticate(e.ctx, tok, "", ""); err == nil {
		t.Fatal("blocked user's token still works")
	}
	if _, err := e.s.Refresh(e.ctx, login.Tokens.RefreshToken, "", ""); err == nil {
		t.Fatal("blocked user's refresh still works")
	}
	_, err = e.s.Login(e.ctx, LoginInput{Email: "anna@example.com", Password: "Flowers123"}, "", "")
	wantCode(t, err, "account_blocked")
	ap, err := e.s.BlockedAppeal(e.ctx, "anna@example.com", "Flowers123", "It was a mistake", "")
	e.must(err)
	_, err = e.s.DecideAppeal(e.ctx, super, ap.ID, domain.AppealApproved, "ok")
	e.must(err)
	if _, err := e.s.Login(e.ctx, LoginInput{Email: "anna@example.com", Password: "Flowers123"}, "", ""); err != nil {
		t.Fatalf("approved appeal should restore access: %v", err)
	}
	if _, err := e.s.Authenticate(e.ctx, tok, "", ""); err == nil {
		t.Fatal("old sessions must stay revoked")
	}
}

// FR-7.1, FR-7.2: only verified buyers review, once per purchase.
func TestReviewsVerifiedOncePerPurchase(t *testing.T) {
	e := newEnv(t)
	f := e.florist("Irina", 55.75, 37.59)
	p := e.product(f, "Peony", 5000)
	c := e.customer("Anna")
	in := CheckoutInput{Method: domain.MethodPickup, PaymentMethod: domain.PayCard}
	buy := func() string {
		e.must(e.add(c, p, 1))
		in.PickupSlots = []PickupSlotInput{{ShopID: f.ShopID, From: e.clock.Add(2 * time.Hour)}}
		o, err := e.s.PlaceOrder(e.ctx, c, in, "")
		e.must(err)
		return o.Suborders[0].ID
	}
	so := buy()
	_, err := e.s.CreateReview(e.ctx, c, ReviewInput{ProductID: p.ID, SuborderID: so, Rating: 5})
	wantCode(t, err, "review_not_allowed") // not received yet
	o, _ := e.s.r.Suborders.Get(e.ctx, so)
	pay, _ := e.s.r.Payments.FindOne(e.ctx, bson.M{"orderId": o.MasterOrderID})
	e.must(e.payEvent(pay, "payment.succeeded"))
	for _, st := range []string{domain.SubPreparing, domain.SubReady, domain.SubPickedUp} {
		_, err := e.s.UpdateSuborderStatus(e.ctx, f, so, st)
		e.must(err)
	}
	_, err = e.s.CreateReview(e.ctx, c, ReviewInput{ProductID: p.ID, SuborderID: so, Rating: 5, Text: "Lovely"})
	e.must(err)
	_, err = e.s.CreateReview(e.ctx, c, ReviewInput{ProductID: p.ID, SuborderID: so, Rating: 4})
	wantCode(t, err, "already_reviewed")
	stranger := e.customer("Eve")
	_, err = e.s.CreateReview(e.ctx, stranger, ReviewInput{ProductID: p.ID, SuborderID: so, Rating: 1})
	wantCode(t, err, "review_not_allowed")
	prod, _ := e.s.r.Products.Get(e.ctx, p.ID)
	if prod.RatingCount != 1 || prod.RatingAvg != 5 {
		t.Fatalf("rating %v/%d", prod.RatingAvg, prod.RatingCount)
	}
}

// FR-1.9: reset link is single-use and time-limited; it revokes sessions.
func TestPasswordResetSingleUse(t *testing.T) {
	e := newEnv(t)
	c := e.customer("Anna")
	tok := e.tokenFor(c)
	e.must(e.s.ForgotPassword(e.ctx, "anna@example.com", ""))
	e.must(e.s.ForgotPassword(e.ctx, "nobody@example.com", "")) // no enumeration
	ob := e.s.Mailer.(*adapters.LogMailer).Outbox
	emails, _ := ob.Snapshot()
	if len(emails) != 1 {
		t.Fatalf("emails = %d", len(emails))
	}
	link := emails[0].Text
	token := link[len(link)-43:]
	e.must(e.s.ResetPassword(e.ctx, token, "NewFlowers456", ""))
	wantCode(t, e.s.ResetPassword(e.ctx, token, "Other12345", ""), "reset_link_invalid")
	if _, err := e.s.Authenticate(e.ctx, tok, "", ""); err == nil {
		t.Fatal("sessions must be revoked after reset")
	}
	_, err := e.s.Login(e.ctx, LoginInput{Email: "anna@example.com", Password: "NewFlowers456"}, "", "")
	e.must(err)
	// expiry
	e.must(e.s.ForgotPassword(e.ctx, "anna@example.com", ""))
	emails, _ = ob.Snapshot()
	t2 := emails[len(emails)-1].Text
	e.clock = e.clock.Add(time.Hour)
	wantCode(t, e.s.ResetPassword(e.ctx, t2[len(t2)-43:], "Other12345", ""), "reset_link_invalid")
}

// FR-8.1–8.3, ADR-10: offer first; acceptance creates a separate order and payment, cart untouched.
func TestCustomBouquetSeparateOrder(t *testing.T) {
	e := newEnv(t)
	f := e.florist("Irina", 55.75, 37.59)
	p := e.product(f, "Peony", 5000)
	c := e.customer("Anna")
	e.must(e.add(c, p, 1))
	req, err := e.s.CreateCustomRequest(e.ctx, c, CustomRequestInput{ShopID: f.ShopID, Colors: []string{"red", "white"}, Notes: "anniversary", BudgetMin: 6000, BudgetMax: 9000})
	e.must(err)
	_, err = e.s.AcceptOffer(e.ctx, c, req.ID, AcceptOfferInput{Method: domain.MethodPickup})
	wantCode(t, err, "invalid_status_transition") // nothing to accept yet
	_, err = e.s.SendOffer(e.ctx, f, req.ID, OfferInput{Price: 8500, Note: "with eucalyptus"})
	e.must(err)
	co, err := e.s.AcceptOffer(e.ctx, c, req.ID, AcceptOfferInput{Method: domain.MethodPickup})
	e.must(err)
	if co.Amount != 8500 || co.Status != domain.CustomOrderAwaitingPayment || co.Payment == nil || co.Payment.CheckoutURL == "" {
		t.Fatalf("custom order %+v", co)
	}
	if n, _ := e.s.r.Orders.Count(e.ctx, bson.M{}); n != 0 {
		t.Fatal("custom bouquet must not create a Master Order")
	}
	cart, _ := e.s.Cart(e.ctx, c)
	if cart.ItemCount != 1 {
		t.Fatal("regular cart must be untouched")
	}
	_, err = e.s.AcceptOffer(e.ctx, c, req.ID, AcceptOfferInput{Method: domain.MethodPickup})
	wantCode(t, err, "invalid_status_transition") // no second order
	pay, _ := e.s.r.Payments.Get(e.ctx, co.Payment.ID)
	e.must(e.payEvent(pay, "payment.succeeded"))
	got, _ := e.s.CustomOrder(e.ctx, f, co.ID)
	if got.Status != domain.CustomOrderPaid {
		t.Fatalf("custom order status %s", got.Status)
	}
	for _, st := range []string{domain.CustomOrderPreparing, domain.CustomOrderReady, domain.CustomOrderCompleted} {
		_, err := e.s.UpdateCustomOrderStatus(e.ctx, f, co.ID, st)
		e.must(err)
	}
}

// Products: 1–10 images, existing categories only, moderation hides from the catalog.
func TestProductRulesAndModeration(t *testing.T) {
	e := newEnv(t)
	f := e.florist("Irina", 55.75, 37.59)
	_, err := e.s.CreateProduct(e.ctx, f, ProductInput{Name: "X", Description: "d", CategoryID: "nope", FlowerTypes: []string{"rose"}, Variants: []VariantInput{{Name: "M", Price: 100}}})
	wantCode(t, err, "validation_failed")
	p := e.product(f, "Peony", 5000)
	_, _, _ = e.s.EnsureSuperAdmin(e.ctx, "root@example.com", "Admin12345", "Root", "Admin")
	su, _ := e.s.r.Users.FindOne(e.ctx, bson.M{"roles": domain.RoleSuperAdmin})
	super := &Actor{UserID: su.ID, Roles: su.Roles, MFA: true}
	res, _ := e.s.Search(e.ctx, nil, SearchInput{Q: "peony"})
	if res.Total != 1 {
		t.Fatalf("search %d", res.Total)
	}
	_, err = e.s.ModerateProduct(e.ctx, super, p.ID, "hide", "misleading photo")
	e.must(err)
	res, _ = e.s.Search(e.ctx, nil, SearchInput{Q: "peony"})
	if res.Total != 0 {
		t.Fatal("moderated product still listed")
	}
	c := e.customer("Anna")
	wantCode(t, e.add(c, p, 1), "product_unavailable")
	// shop suspension removes products from new purchases too
	_, err = e.s.ModerateProduct(e.ctx, super, p.ID, "restore", "")
	e.must(err)
	_, err = e.s.SetShopStatus(e.ctx, super, f.ShopID, domain.ShopSuspended, "documents")
	e.must(err)
	wantCode(t, e.add(c, p, 1), "product_unavailable")
	_, err = e.s.ShopAppeal(e.ctx, e.refresh(f), "fixed")
	e.must(err)
}

// FR-2.3: combined filters and distance.
func TestSearchFiltersAndDistance(t *testing.T) {
	e := newEnv(t)
	near := e.florist("Irina", 55.75, 37.59)
	far := e.florist("Max", 59.93, 30.33) // Saint Petersburg
	e.product(near, "Rose Near", 3000)
	e.product(far, "Rose Far", 2000)
	la, ln := lat0, lng0
	res, err := e.s.Search(e.ctx, nil, SearchInput{Flower: []string{"rose"}, Lat: &la, Lng: &ln, RadiusKm: 20, Sort: "distance"})
	e.must(err)
	if res.Total != 1 || res.Items[0].Name != "Rose Near" || res.Items[0].DistanceKm == nil {
		t.Fatalf("distance filter: %+v", res.Items)
	}
	res, _ = e.s.Search(e.ctx, nil, SearchInput{MaxPrice: 2500})
	if res.Total != 1 || res.Items[0].Name != "Rose Far" {
		t.Fatal("price filter")
	}
	shops, _ := e.s.SearchShops(e.ctx, nil, ShopSearchInput{MapOnly: true})
	if shops.Total != 2 {
		t.Fatal("map shops")
	}
	recs, _ := e.s.Recommendations(e.ctx, near, 10)
	for _, r := range recs {
		if r.ShopID == near.ShopID {
			t.Fatal("own products recommended")
		}
	}
}

// FR-9.4/9.5: deletion anonymises personal data, keeps orders, closes the shop.
func TestDeleteAccount(t *testing.T) {
	e := newEnv(t)
	f := e.florist("Irina", 55.75, 37.59)
	p := e.product(f, "Peony", 5000)
	e.must(e.s.DeleteAccount(e.ctx, f, "Flowers123"))
	u, _ := e.s.r.Users.Get(e.ctx, f.UserID)
	if u.Status != domain.UserDeleted || u.Phone != "" || u.FirstName != "Deleted" {
		t.Fatalf("not anonymised: %+v", u)
	}
	c := e.customer("Anna")
	wantCode(t, e.add(c, p, 1), "product_unavailable")
	if _, err := e.s.Login(e.ctx, LoginInput{Email: "irina@example.com", Password: "Flowers123"}, "", ""); err == nil {
		t.Fatal("deleted account can sign in")
	}
}
