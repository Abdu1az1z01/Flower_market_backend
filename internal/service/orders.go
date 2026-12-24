package service

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Abdu1az1z01/flower_market_backend/internal/datastore"
	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/repository"
)

// ---------- Order management (FR-4.x, FR-5.6–5.10, SRS §3.6, SAD §6.2–6.6) ----------

type SuborderItemView struct {
	domain.SuborderItem
	ImageURL string `json:"imageUrl,omitempty"`
}

type SuborderView struct {
	ID             string                `json:"id"`
	Number         string                `json:"number"`
	MasterOrderID  string                `json:"masterOrderId"`
	OrderNumber    string                `json:"orderNumber"`
	ShopID         string                `json:"shopId"`
	ShopName       string                `json:"shopName"`
	ShopAddress    string                `json:"shopAddress,omitempty"`
	ShopLocation   *domain.GeoPoint      `json:"shopLocation,omitempty"`
	Method         string                `json:"method"`
	Items          []SuborderItemView    `json:"items"`
	Subtotal       int64                 `json:"subtotal"`
	PickupSlot     *domain.TimeWindow    `json:"pickupSlot,omitempty"`
	Status         string                `json:"status"`
	History        []domain.StatusChange `json:"history"`
	Unfulfillable  *domain.Unfulfillable `json:"unfulfillable,omitempty"`
	ConversationID string                `json:"conversationId,omitempty"`
	// seller view only
	Customer *CustomerBrief `json:"customer,omitempty"`
	// For delivery: how many other shops of the same order are Ready (courier waits for all).
	OtherShopsReady int               `json:"otherShopsReady"`
	OtherShops      int               `json:"otherShops"`
	Recipient       *domain.Recipient `json:"recipient,omitempty"`
	DeliveryAddress *domain.Address   `json:"deliveryAddress,omitempty"`
	CardMessage     string            `json:"cardMessage,omitempty"`
	Comment         string            `json:"comment,omitempty"`
	CreatedAt       time.Time         `json:"createdAt"`
	UpdatedAt       time.Time         `json:"updatedAt"`
}

type CustomerBrief struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type DeliveryView struct {
	Status            string                `json:"status"`
	Fee               int64                 `json:"fee"`
	DistanceKm        float64               `json:"distanceKm"`
	ETA               *time.Time            `json:"eta,omitempty"`
	TrackingAvailable bool                  `json:"trackingAvailable"`
	CourierLocation   *domain.GeoPoint      `json:"courierLocation,omitempty"`
	Route             []domain.GeoPoint     `json:"route,omitempty"`
	Stops             []domain.DeliveryStop `json:"stops"`
	CODAmount         int64                 `json:"codAmount"`
	CODCollected      bool                  `json:"codCollected"`
}

type PaymentView struct {
	ID          string          `json:"id"`
	Method      string          `json:"method"`
	Status      string          `json:"status"`
	Amount      int64           `json:"amount"`
	Currency    string          `json:"currency"`
	Provider    string          `json:"provider"`
	CheckoutURL string          `json:"checkoutUrl,omitempty"`
	Refunds     []domain.Refund `json:"refunds"`
}

type OrderView struct {
	ID                   string                `json:"id"`
	Number               string                `json:"number"`
	CustomerID           string                `json:"customerId"`
	Method               string                `json:"method"`
	Status               string                `json:"status"`
	Recipient            domain.Recipient      `json:"recipient"`
	Address              *domain.Address       `json:"address,omitempty"`
	DeliveryWindow       *domain.TimeWindow    `json:"deliveryWindow,omitempty"`
	Comment              string                `json:"comment,omitempty"`
	CardMessage          string                `json:"cardMessage,omitempty"`
	Currency             string                `json:"currency"`
	Subtotal             int64                 `json:"subtotal"`
	DeliveryFee          int64                 `json:"deliveryFee"`
	Total                int64                 `json:"total"`
	PaymentMethod        string                `json:"paymentMethod"`
	PaymentStatus        string                `json:"paymentStatus"`
	Payment              *PaymentView          `json:"payment,omitempty"`
	Suborders            []SuborderView        `json:"suborders"`
	Delivery             *DeliveryView         `json:"delivery,omitempty"`
	DecisionRequired     *domain.Unfulfillable `json:"decisionRequired,omitempty"`
	RefundReviewRequired bool                  `json:"refundReviewRequired"`
	CanCancel            bool                  `json:"canCancel"`
	CancelReason         string                `json:"cancelReason,omitempty"`
	CreatedAt            time.Time             `json:"createdAt"`
	UpdatedAt            time.Time             `json:"updatedAt"`
}

func (s *Service) suborderView(so *domain.Suborder) SuborderView {
	v := SuborderView{ID: so.ID, Number: so.Number, MasterOrderID: so.MasterOrderID, OrderNumber: so.OrderNumber, ShopID: so.ShopID, ShopName: so.ShopName,
		Method: so.Method, Subtotal: so.Subtotal, PickupSlot: so.PickupSlot, Status: so.Status, History: so.History, Unfulfillable: so.Unfulfillable,
		ConversationID: so.ConversationID, CreatedAt: so.CreatedAt, UpdatedAt: so.UpdatedAt, Items: []SuborderItemView{}}
	for _, it := range so.Items {
		iv := SuborderItemView{SuborderItem: it}
		if it.ImageKey != "" {
			iv.ImageURL = s.publicURL(it.ImageKey)
		}
		v.Items = append(v.Items, iv)
	}
	if v.History == nil {
		v.History = []domain.StatusChange{}
	}
	return v
}

func (s *Service) deliveryView(d *domain.Delivery) *DeliveryView {
	v := &DeliveryView{Status: d.Status, Fee: d.Fee, DistanceKm: d.DistanceKm, TrackingAvailable: d.TrackingAvailable, Stops: d.Stops, CODAmount: d.CODAmount, CODCollected: d.CODCollected}
	// show ETA/location/route only when the partner provides them — nothing invented (US-B15)
	if d.TrackingAvailable {
		v.ETA, v.CourierLocation, v.Route = d.ETA, d.CourierLocation, d.Route
	}
	if v.Stops == nil {
		v.Stops = []domain.DeliveryStop{}
	}
	return v
}

func paymentView(p *domain.Payment) *PaymentView {
	v := &PaymentView{ID: p.ID, Method: p.Method, Status: p.Status, Amount: p.Amount, Currency: p.Currency, Provider: p.Provider, Refunds: p.Refunds}
	if p.Status == domain.PaymentPending {
		v.CheckoutURL = p.CheckoutURL
	}
	if v.Refunds == nil {
		v.Refunds = []domain.Refund{}
	}
	return v
}

func (s *Service) orderView(ctx context.Context, viewer *Actor, o *domain.Order, list bool) (*OrderView, error) {
	v := &OrderView{ID: o.ID, Number: o.Number, CustomerID: o.CustomerID, Method: o.Method, Status: o.Status, Recipient: o.Recipient, Address: o.Address,
		DeliveryWindow: o.DeliveryWindow, Comment: o.Comment, CardMessage: o.CardMessage, Currency: o.Currency, Subtotal: o.Subtotal, DeliveryFee: o.DeliveryFee,
		Total: o.Total, PaymentMethod: o.PaymentMethod, PaymentStatus: o.PaymentStatus, DecisionRequired: o.DecisionRequired,
		RefundReviewRequired: o.RefundReviewRequired, CanCancel: domain.OrderCancellableByCustomer(o), CancelReason: o.CancelReason,
		CreatedAt: o.CreatedAt, UpdatedAt: o.UpdatedAt, Suborders: []SuborderView{}}
	subs, err := s.r.SubordersOf(ctx, o.ID)
	if err != nil {
		return nil, err
	}
	for i := range subs {
		sv := s.suborderView(&subs[i])
		if sh, err := s.r.Shops.Get(ctx, subs[i].ShopID); err == nil {
			sv.ShopAddress, sv.ShopLocation = sh.Address, sh.Location
		}
		v.Suborders = append(v.Suborders, sv)
	}
	if list {
		return v, nil
	}
	if o.PaymentID != "" {
		if p, err := s.r.Payments.Get(ctx, o.PaymentID); err == nil {
			v.Payment = paymentView(p)
		}
	}
	if o.DeliveryID != "" {
		if d, err := s.r.Deliveries.Get(ctx, o.DeliveryID); err == nil {
			v.Delivery = s.deliveryView(d)
		}
	}
	return v, nil
}

type OrderFilter struct {
	Status string `json:"status"` // active | completed | cancelled | <status>
	Page   int    `json:"page"`
	Size   int    `json:"pageSize"`
}

// MyOrders lists only the caller's own orders (US-B7).
func (s *Service) MyOrders(ctx context.Context, a *Actor, f OrderFilter) (*Page[OrderView], error) {
	if err := requireShopper(a); err != nil {
		return nil, err
	}
	q := bson.M{"customerId": a.UserID}
	switch f.Status {
	case "":
	case "active":
		q["status"] = bson.M{"$nin": bson.A{domain.OrderDelivered, domain.OrderCancelled}}
	case "completed":
		q["status"] = domain.OrderDelivered
	default:
		q["status"] = f.Status
	}
	pg := repository.NewPaging(f.Page, f.Size)
	items, total, err := s.r.Orders.Page(ctx, q, []datastore.SortField{desc("createdAt"), asc("_id")}, pg)
	if err != nil {
		return nil, err
	}
	out := &Page[OrderView]{Total: total, Page: pg.Page, PageSize: pg.Size, Items: []OrderView{}}
	for i := range items {
		v, err := s.orderView(ctx, a, &items[i], true)
		if err != nil {
			return nil, err
		}
		out.Items = append(out.Items, *v)
	}
	return out, nil
}

func (s *Service) myOrder(ctx context.Context, a *Actor, id string) (*domain.Order, error) {
	if err := requireShopper(a); err != nil {
		return nil, err
	}
	o, err := s.r.Orders.Get(ctx, id)
	if err != nil || o.CustomerID != a.UserID {
		return nil, domain.ErrNotFound // never reveal other customers' orders
	}
	return o, nil
}

func (s *Service) MyOrder(ctx context.Context, a *Actor, id string) (*OrderView, error) {
	o, err := s.myOrder(ctx, a, id)
	if err != nil {
		return nil, err
	}
	return s.orderView(ctx, a, o, false)
}

// Tracking refreshes the courier position from the partner when it supports tracking.
func (s *Service) Tracking(ctx context.Context, a *Actor, id string) (*DeliveryView, error) {
	o, err := s.myOrder(ctx, a, id)
	if err != nil {
		return nil, err
	}
	if o.DeliveryID == "" {
		return nil, domain.ErrNotFound
	}
	d, err := s.r.Deliveries.Get(ctx, o.DeliveryID)
	if err != nil {
		return nil, err
	}
	if d.TrackingAvailable && d.Status != domain.DeliveryDelivered && d.Status != domain.DeliveryCancelled {
		if t, err := s.Delivery.Track(ctx, d.ProviderRef); err == nil {
			set := bson.M{"updatedAt": s.now()}
			if t.ETA != nil {
				set["eta"] = t.ETA
				d.ETA = t.ETA
			}
			if t.CourierLocation != nil {
				set["courierLocation"] = t.CourierLocation
				d.CourierLocation = t.CourierLocation
			}
			if len(t.Route) > 0 {
				set["route"] = t.Route
				d.Route = t.Route
			}
			_ = s.r.Deliveries.Update(ctx, d.ID, bson.M{"$set": set})
		}
	}
	return s.deliveryView(d), nil
}

// ---------- aggregation & courier readiness ----------

// recompute derives the Master Order status from suborders + delivery and, for delivery
// orders, dispatches the courier the moment every active suborder is Ready (FR-4.8).
func (s *Service) recompute(ctx context.Context, orderID string) (*domain.Order, error) {
	o, err := s.r.Orders.Get(ctx, orderID)
	if err != nil {
		return nil, err
	}
	if o.Status == domain.OrderCancelled {
		return o, nil
	}
	subs, err := s.r.SubordersOf(ctx, o.ID)
	if err != nil {
		return nil, err
	}
	sts := make([]string, len(subs))
	for i, so := range subs {
		sts[i] = so.Status
	}
	var del *domain.Delivery
	dStatus := ""
	if o.DeliveryID != "" {
		if del, err = s.r.Deliveries.Get(ctx, o.DeliveryID); err == nil {
			dStatus = del.Status
		}
	}
	confirmed := o.ConfirmedAt != nil
	next := domain.AggregateOrderStatus(confirmed, o.Method, sts, dStatus)

	// courier readiness: all active suborders Ready → dispatch once
	if o.Method == domain.MethodDelivery && del != nil && del.Status == domain.DeliveryBooked && next == domain.OrderReadyForPickup {
		if err := s.Delivery.Dispatch(ctx, del.ProviderRef); err != nil {
			s.Log.Error("courier dispatch failed", "err", err, "order", o.ID)
		} else {
			n, _ := s.r.Deliveries.UpdateWhere(ctx, bson.M{"_id": del.ID, "status": domain.DeliveryBooked}, bson.M{"$set": bson.M{"status": domain.DeliveryCourierAssigned, "updatedAt": s.now()}})
			if n > 0 {
				s.notify(ctx, o.CustomerID, NOrderStatus, "Courier on the way to the shops", "All shops are ready. One courier is collecting order "+o.Number+".", map[string]string{"orderId": o.ID, "status": next})
			}
		}
	}
	if next != o.Status {
		set := bson.M{"status": next, "updatedAt": s.now()}
		if next == domain.OrderDelivered {
			set["deliveredAt"] = s.now()
		}
		if next == domain.OrderCancelled {
			set["cancelledAt"] = s.now()
		}
		if err := s.r.Orders.Update(ctx, o.ID, bson.M{"$set": set}); err != nil {
			return nil, err
		}
		if next != domain.OrderReadyForPickup || o.Method == domain.MethodPickup {
			s.notify(ctx, o.CustomerID, NOrderStatus, "Order update", fmt.Sprintf("Order %s: %s", o.Number, next), map[string]string{"orderId": o.ID, "status": next})
		}
		o.Status = next
	}
	return o, nil
}

func (s *Service) setSuborderStatus(ctx context.Context, so *domain.Suborder, to, by, note string) error {
	n, err := s.r.Suborders.UpdateWhere(ctx, bson.M{"_id": so.ID, "status": so.Status}, bson.M{
		"$set":  bson.M{"status": to, "updatedAt": s.now()},
		"$push": bson.M{"history": domain.StatusChange{Status: to, By: by, At: s.now(), Note: note}},
	})
	if err != nil {
		return err
	}
	if n == 0 {
		return domain.ErrBadTransition // changed concurrently
	}
	so.Status = to
	if to == domain.SubCompleted {
		s.recordPayout(ctx, so)
	}
	return nil
}

// recordPayout notes what the florist is owed; real settlement is TBD (FR-5.5).
func (s *Service) recordPayout(ctx context.Context, so *domain.Suborder) {
	o, err := s.r.Orders.Get(ctx, so.MasterOrderID)
	if err != nil {
		return
	}
	commission := int64(float64(so.Subtotal)*s.Cfg.CommissionPercent/100 + 0.5)
	p := domain.SellerPayout{ID: repository.NewID(), SuborderID: so.ID, FloristID: so.SellerID, ShopID: so.ShopID, Gross: so.Subtotal, Commission: commission,
		Net: so.Subtotal - commission, Currency: o.Currency, Method: o.PaymentMethod, Status: "recorded", CreatedAt: s.now()}
	if err := s.r.Payouts.Insert(ctx, &p); err != nil && !repository.IsDuplicate(err) {
		s.Log.Error("payout record failed", "err", err)
	}
}

// ---------- seller suborders (US-S5, US-S11) ----------

type SuborderFilter struct {
	Status string `json:"status"` // new | active | done | <status>
	Page   int    `json:"page"`
	Size   int    `json:"pageSize"`
}

func (s *Service) SellerSuborders(ctx context.Context, a *Actor, f SuborderFilter) (*Page[SuborderView], error) {
	if err := requireFlorist(a); err != nil {
		return nil, err
	}
	q := bson.M{"shopId": a.ShopID, "visibleToSeller": true} // only own shop
	switch f.Status {
	case "":
	case "new":
		q["status"] = domain.SubPending
	case "active":
		q["status"] = bson.M{"$in": bson.A{domain.SubPending, domain.SubAccepted, domain.SubPreparing, domain.SubReady}}
	case "done":
		q["status"] = bson.M{"$in": bson.A{domain.SubPickedUp, domain.SubCompleted, domain.SubCancelled}}
	default:
		q["status"] = f.Status
	}
	pg := repository.NewPaging(f.Page, f.Size)
	items, total, err := s.r.Suborders.Page(ctx, q, []datastore.SortField{desc("createdAt"), asc("_id")}, pg)
	if err != nil {
		return nil, err
	}
	out := &Page[SuborderView]{Total: total, Page: pg.Page, PageSize: pg.Size, Items: []SuborderView{}}
	for i := range items {
		out.Items = append(out.Items, s.sellerSuborderView(ctx, &items[i]))
	}
	return out, nil
}

func (s *Service) sellerSuborderView(ctx context.Context, so *domain.Suborder) SuborderView {
	v := s.suborderView(so)
	if u, err := s.r.Users.Get(ctx, so.CustomerID); err == nil {
		v.Customer = &CustomerBrief{ID: u.ID, Name: fullName(u)}
	}
	if o, err := s.r.Orders.Get(ctx, so.MasterOrderID); err == nil {
		v.Recipient, v.CardMessage, v.Comment = &o.Recipient, o.CardMessage, o.Comment
		if o.Method == domain.MethodDelivery {
			v.DeliveryAddress = o.Address
		}
	}
	if so.Method == domain.MethodDelivery {
		others, _ := s.r.SubordersOf(ctx, so.MasterOrderID)
		for _, x := range others {
			if x.ID == so.ID || x.Status == domain.SubCancelled {
				continue
			}
			v.OtherShops++
			if x.Status == domain.SubReady || x.Status == domain.SubPickedUp || x.Status == domain.SubCompleted {
				v.OtherShopsReady++
			}
		}
	}
	return v
}

func (s *Service) ownSuborder(ctx context.Context, a *Actor, id string) (*domain.Suborder, error) {
	if err := requireFlorist(a); err != nil {
		return nil, err
	}
	so, err := s.r.Suborders.Get(ctx, id)
	if err != nil || so.ShopID != a.ShopID || !so.VisibleToSeller {
		return nil, domain.ErrNotFound // other shops' suborders are invisible
	}
	return so, nil
}

func (s *Service) SellerSuborder(ctx context.Context, a *Actor, id string) (*SuborderView, error) {
	so, err := s.ownSuborder(ctx, a, id)
	if err != nil {
		return nil, err
	}
	v := s.sellerSuborderView(ctx, so)
	return &v, nil
}

// UpdateSuborderStatus applies a florist transition from the default matrix.
func (s *Service) UpdateSuborderStatus(ctx context.Context, a *Actor, id, to string) (*SuborderView, error) {
	so, err := s.ownSuborder(ctx, a, id)
	if err != nil {
		return nil, err
	}
	o, err := s.r.Orders.Get(ctx, so.MasterOrderID)
	if err != nil {
		return nil, err
	}
	if o.Status == domain.OrderCancelled || o.DecisionRequired != nil && o.DecisionRequired.SuborderID == so.ID {
		return nil, domain.ErrBadTransition
	}
	if !domain.CanTransitionSuborder(so.Status, to, so.Method, domain.ActorFlorist) {
		return nil, domain.ErrBadTransition
	}
	if err := s.setSuborderStatus(ctx, so, to, a.UserID, ""); err != nil {
		return nil, err
	}
	// pickup: handing over completes the suborder
	if so.Method == domain.MethodPickup && to == domain.SubPickedUp {
		_ = s.setSuborderStatus(ctx, so, domain.SubCompleted, domain.ActorSystem, "collected by customer")
	}
	if to == domain.SubReady && so.Method == domain.MethodPickup {
		s.notify(ctx, o.CustomerID, NOrderStatus, "Ready for pickup", so.ShopName+" has your bouquet ready ("+so.Number+").", map[string]string{"orderId": o.ID, "suborderId": so.ID})
	}
	if _, err := s.recompute(ctx, o.ID); err != nil {
		return nil, err
	}
	return s.SellerSuborder(ctx, a, id)
}

// ReportUnfulfillable: the florist can't do the suborder; the customer chooses
// "cancel entire order" or "continue with remaining items" (FR-5.9).
func (s *Service) ReportUnfulfillable(ctx context.Context, a *Actor, id, reason string) (*SuborderView, error) {
	so, err := s.ownSuborder(ctx, a, id)
	if err != nil {
		return nil, err
	}
	if domain.SuborderFinal(so.Status) || so.Status == domain.SubPickedUp {
		return nil, domain.ErrBadTransition
	}
	reason = clean(reason, 500)
	if reason == "" {
		return nil, domain.Validation(map[string]string{"reason": "required"})
	}
	o, err := s.r.Orders.Get(ctx, so.MasterOrderID)
	if err != nil {
		return nil, err
	}
	if o.DecisionRequired != nil {
		return nil, domain.ErrConflict // one open decision at a time
	}
	u := domain.Unfulfillable{SuborderID: so.ID, ShopID: so.ShopID, Reason: reason, At: s.now()}
	subs, _ := s.r.SubordersOf(ctx, o.ID)
	active := 0
	for _, x := range subs {
		if x.Status != domain.SubCancelled {
			active++
		}
	}
	if err := s.r.Suborders.Update(ctx, so.ID, bson.M{"$set": bson.M{"unfulfillable": u, "updatedAt": s.now()}}); err != nil {
		return nil, err
	}
	if active <= 1 {
		// the only remaining part: nothing to continue with → full cancellation
		if _, err := s.cancelOrder(ctx, o, domain.ActorSystem, "shop can't fulfil: "+reason); err != nil {
			return nil, err
		}
	} else {
		if err := s.r.Orders.Update(ctx, o.ID, bson.M{"$set": bson.M{"decisionRequired": u, "updatedAt": s.now()}}); err != nil {
			return nil, err
		}
		s.notify(ctx, o.CustomerID, NDecisionRequired, "Choose what to do", so.ShopName+" can't fulfil part of order "+o.Number+".", map[string]string{"orderId": o.ID, "suborderId": so.ID})
	}
	return s.SellerSuborder(ctx, a, id)
}

// Decide answers the unfulfillable question (US-B19).
func (s *Service) Decide(ctx context.Context, a *Actor, orderID, decision string) (*OrderView, error) {
	o, err := s.myOrder(ctx, a, orderID)
	if err != nil {
		return nil, err
	}
	if o.DecisionRequired == nil {
		return nil, domain.ErrConflict
	}
	switch decision {
	case "cancel_all":
		if _, err := s.cancelOrder(ctx, o, a.UserID, "customer cancelled after a shop couldn't fulfil"); err != nil {
			return nil, err
		}
	case "continue":
		so, err := s.r.Suborders.Get(ctx, o.DecisionRequired.SuborderID)
		if err != nil {
			return nil, err
		}
		if !domain.SuborderFinal(so.Status) {
			if err := s.setSuborderStatus(ctx, so, domain.SubCancelled, a.UserID, "continue with remaining items"); err != nil {
				return nil, err
			}
		}
		// partial refund and delivery recalculation are TBD (FR-5.7, US-B19 #3): flag for review
		set := bson.M{"updatedAt": s.now(), "subtotal": o.Subtotal - so.Subtotal}
		set["total"] = o.Total - so.Subtotal
		if o.PaymentStatus == domain.PaymentPaid {
			set["refundReviewRequired"] = true
		}
		if err := s.r.Orders.Update(ctx, o.ID, bson.M{"$set": set, "$unset": bson.M{"decisionRequired": ""}}); err != nil {
			return nil, err
		}
		if o.DeliveryID != "" {
			_, _ = s.r.Deliveries.UpdateWhere(ctx, bson.M{"_id": o.DeliveryID}, bson.M{"$pull": bson.M{"stops": bson.M{"suborderId": so.ID}}})
			if o.PaymentMethod == domain.PayCOD {
				_, _ = s.r.Deliveries.UpdateWhere(ctx, bson.M{"_id": o.DeliveryID}, bson.M{"$set": bson.M{"codAmount": o.Total - so.Subtotal}})
			}
		}
		s.notify(ctx, so.SellerID, NSuborderCancelled, "Suborder cancelled", "Suborder "+so.Number+" was cancelled by the customer.", map[string]string{"suborderId": so.ID})
		if _, err := s.recompute(ctx, o.ID); err != nil {
			return nil, err
		}
	default:
		return nil, domain.Validation(map[string]string{"decision": "invalid"})
	}
	return s.MyOrder(ctx, a, orderID)
}

// CancelOrder: any time before delivery, also after preparation started (FR-5.8).
func (s *Service) CancelOrder(ctx context.Context, a *Actor, id, reason string) (*OrderView, error) {
	o, err := s.myOrder(ctx, a, id)
	if err != nil {
		return nil, err
	}
	if !domain.OrderCancellableByCustomer(o) {
		return nil, domain.ErrCannotCancel
	}
	if _, err := s.cancelOrder(ctx, o, a.UserID, clean(reason, 300)); err != nil {
		return nil, err
	}
	return s.MyOrder(ctx, a, id)
}

// cancelOrder cancels every suborder, the delivery and the payment; online payments get
// an automatic full refund (FR-5.6, FR-5.10). The refund is final once the provider confirms.
func (s *Service) cancelOrder(ctx context.Context, o *domain.Order, by, reason string) (*domain.Order, error) {
	now := s.now()
	subs, err := s.r.SubordersOf(ctx, o.ID)
	if err != nil {
		return nil, err
	}
	for i := range subs {
		so := &subs[i]
		if so.Status == domain.SubCancelled || so.Status == domain.SubCompleted {
			continue
		}
		if err := s.setSuborderStatus(ctx, so, domain.SubCancelled, by, reason); err != nil {
			return nil, err
		}
		if so.VisibleToSeller {
			s.notify(ctx, so.SellerID, NSuborderCancelled, "Suborder cancelled", "Suborder "+so.Number+" was cancelled.", map[string]string{"suborderId": so.ID})
		}
	}
	if o.DeliveryID != "" {
		if d, err := s.r.Deliveries.Get(ctx, o.DeliveryID); err == nil && d.Status != domain.DeliveryCancelled {
			_ = s.Delivery.Cancel(ctx, d.ProviderRef)
			_ = s.r.Deliveries.Update(ctx, d.ID, bson.M{"$set": bson.M{"status": domain.DeliveryCancelled, "updatedAt": now}})
		}
	}
	payStatus := o.PaymentStatus
	if o.PaymentID != "" {
		if p, err := s.r.Payments.Get(ctx, o.PaymentID); err == nil {
			payStatus = s.cancelPayment(ctx, p, "order cancelled")
		}
	}
	n, err := s.r.Orders.UpdateWhere(ctx, bson.M{"_id": o.ID, "status": bson.M{"$ne": domain.OrderCancelled}}, bson.M{"$set": bson.M{
		"status": domain.OrderCancelled, "paymentStatus": payStatus, "cancelReason": reason, "cancelledBy": by, "cancelledAt": now, "updatedAt": now},
		"$unset": bson.M{"decisionRequired": ""}})
	if err != nil {
		return nil, err
	}
	if n > 0 {
		s.notify(ctx, o.CustomerID, NOrderCancelled, "Order cancelled", "Order "+o.Number+" was cancelled.", map[string]string{"orderId": o.ID})
	}
	return s.r.Orders.Get(ctx, o.ID)
}
