package service

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Abdu1az1z01/flower_market_backend/internal/adapters"
	"github.com/Abdu1az1z01/flower_market_backend/internal/datastore"
	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/repository"
)

// ---------- Custom bouquet (FR-8.1–8.3, SAD §6.5, US-B20/B21, US-S12) ----------

type CustomRequestInput struct {
	ShopID            string   `json:"shopId"`
	Occasion          string   `json:"occasion"`
	FlowerTypes       []string `json:"flowerTypes"`
	Colors            []string `json:"colors"`
	Composition       string   `json:"composition"`
	BudgetMin         int64    `json:"budgetMin"`
	BudgetMax         int64    `json:"budgetMax"`
	Notes             string   `json:"notes"`
	ReferencePhotoIDs []string `json:"referencePhotoIds"`
}

type CustomRequestView struct {
	ID              string             `json:"id"`
	Number          string             `json:"number"`
	CustomerID      string             `json:"customerId"`
	CustomerName    string             `json:"customerName,omitempty"`
	ShopID          string             `json:"shopId"`
	ShopName        string             `json:"shopName"`
	Occasion        string             `json:"occasion"`
	FlowerTypes     []string           `json:"flowerTypes"`
	Colors          []string           `json:"colors"`
	Composition     string             `json:"composition"`
	BudgetMin       int64              `json:"budgetMin"`
	BudgetMax       int64              `json:"budgetMax"`
	Notes           string             `json:"notes"`
	ReferencePhotos []string           `json:"referencePhotos"` // signed URLs
	Status          string             `json:"status"`
	Offer           *domain.PriceOffer `json:"offer,omitempty"`
	RejectReason    string             `json:"rejectReason,omitempty"`
	ConversationID  string             `json:"conversationId"`
	CustomOrderID   string             `json:"customOrderId,omitempty"`
	Currency        string             `json:"currency"`
	CreatedAt       time.Time          `json:"createdAt"`
	UpdatedAt       time.Time          `json:"updatedAt"`
}

func (s *Service) customRequestView(ctx context.Context, r *domain.CustomBouquetRequest, forSeller bool) CustomRequestView {
	v := CustomRequestView{ID: r.ID, Number: r.Number, CustomerID: r.CustomerID, ShopID: r.ShopID, Occasion: r.Occasion, FlowerTypes: r.FlowerTypes, Colors: r.Colors,
		Composition: r.Composition, BudgetMin: r.BudgetMin, BudgetMax: r.BudgetMax, Notes: r.Notes, Status: r.Status, Offer: r.Offer, RejectReason: r.RejectReason,
		ConversationID: r.ConversationID, CustomOrderID: r.CustomOrderID, Currency: s.Cfg.BaseCurrency, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, ReferencePhotos: []string{}}
	for _, k := range r.ReferenceKeys {
		v.ReferencePhotos = append(v.ReferencePhotos, s.privateURL(k))
	}
	if sh, err := s.r.Shops.Get(ctx, r.ShopID); err == nil {
		v.ShopName = sh.Name
	}
	if forSeller {
		if u, err := s.r.Users.Get(ctx, r.CustomerID); err == nil {
			v.CustomerName = fullName(u)
		}
	}
	for _, f := range []*[]string{&v.FlowerTypes, &v.Colors} {
		if *f == nil {
			*f = []string{}
		}
	}
	return v
}

// CreateCustomRequest goes to another owner's shop only; the regular cart is untouched.
func (s *Service) CreateCustomRequest(ctx context.Context, a *Actor, in CustomRequestInput) (*CustomRequestView, error) {
	if err := requireShopper(a); err != nil {
		return nil, err
	}
	sh, err := s.r.Shops.Get(ctx, in.ShopID)
	if err != nil || sh.Status != domain.ShopActive {
		return nil, domain.Validation(map[string]string{"shopId": "not_available"})
	}
	if sh.OwnerID == a.UserID {
		return nil, domain.ErrOwnShop // FR-8.1: not at your own shop
	}
	fe := fieldErrs{}
	in.Composition, in.Notes = clean(in.Composition, 1000), clean(in.Notes, 2000)
	if in.Composition == "" && in.Notes == "" {
		fe.add("notes", "required")
	}
	if in.BudgetMin < 0 || in.BudgetMax <= 0 || in.BudgetMin > in.BudgetMax || in.BudgetMax > 100_000_00 {
		fe.add("budget", "invalid_range")
	}
	if err := fe.err(); err != nil {
		return nil, err
	}
	refs, err := s.ownedFiles(ctx, a, in.ReferencePhotoIDs, domain.FileReference, domain.FileChat)
	if err != nil {
		return nil, err
	}
	if len(refs) > 5 {
		return nil, domain.Validation(map[string]string{"referencePhotoIds": "too_many"})
	}
	now := s.now()
	r := domain.CustomBouquetRequest{ID: repository.NewID(), Number: s.number("CB"), CustomerID: a.UserID, ShopID: sh.ID, FloristID: sh.OwnerID,
		Occasion: clean(in.Occasion, 60), FlowerTypes: cleanList(in.FlowerTypes, 15, 40), Colors: cleanList(in.Colors, 10, 30), Composition: in.Composition,
		BudgetMin: in.BudgetMin, BudgetMax: in.BudgetMax, Notes: in.Notes, ReferenceKeys: keysOf(refs), Status: domain.CustomRequestOpen,
		OfferHistory: []domain.PriceOffer{}, CreatedAt: now, UpdatedAt: now}
	conv, err := s.ensureConversation(ctx, domain.ConvCustomRequest, r.ID, a.UserID, sh.OwnerID, sh.ID, "Custom bouquet "+r.Number)
	if err != nil {
		return nil, err
	}
	r.ConversationID = conv.ID
	if err := s.r.CustomRequests.Insert(ctx, &r); err != nil {
		return nil, err
	}
	s.systemMessage(ctx, conv, "request_created", "Custom bouquet request "+r.Number+" created.")
	s.notify(ctx, sh.OwnerID, NCustomRequest, "New custom request", "Custom bouquet request "+r.Number+" is waiting for your offer.", map[string]string{"customRequestId": r.ID})
	v := s.customRequestView(ctx, &r, false)
	return &v, nil
}

func (s *Service) MyCustomRequests(ctx context.Context, a *Actor) ([]CustomRequestView, error) {
	if err := requireShopper(a); err != nil {
		return nil, err
	}
	list, err := s.r.CustomRequests.List(ctx, bson.M{"customerId": a.UserID}, datastore.FindOpts{Sort: []datastore.SortField{desc("createdAt")}, Limit: 100})
	if err != nil {
		return nil, err
	}
	out := []CustomRequestView{}
	for i := range list {
		out = append(out, s.customRequestView(ctx, &list[i], false))
	}
	return out, nil
}

// CustomRequest is readable by its customer and by the florist of that shop only.
func (s *Service) CustomRequest(ctx context.Context, a *Actor, id string) (*CustomRequestView, error) {
	r, err := s.r.CustomRequests.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	switch {
	case r.CustomerID == a.UserID:
		v := s.customRequestView(ctx, r, false)
		return &v, nil
	case a.ShopID != "" && r.ShopID == a.ShopID && a.Has(domain.RoleFlorist):
		v := s.customRequestView(ctx, r, true)
		return &v, nil
	}
	return nil, domain.ErrNotFound
}

func (s *Service) SellerCustomRequests(ctx context.Context, a *Actor, status string) ([]CustomRequestView, error) {
	if err := requireFlorist(a); err != nil {
		return nil, err
	}
	q := bson.M{"shopId": a.ShopID}
	if status != "" {
		q["status"] = status
	}
	list, err := s.r.CustomRequests.List(ctx, q, datastore.FindOpts{Sort: []datastore.SortField{desc("updatedAt")}, Limit: 200})
	if err != nil {
		return nil, err
	}
	out := []CustomRequestView{}
	for i := range list {
		out = append(out, s.customRequestView(ctx, &list[i], true))
	}
	return out, nil
}

type OfferInput struct {
	Price           int64  `json:"price"`
	Note            string `json:"note"`
	PrepTimeMinutes int    `json:"prepTimeMinutes"`
}

// SendOffer: the florist proposes a price; nothing is charged until the customer accepts.
func (s *Service) SendOffer(ctx context.Context, a *Actor, id string, in OfferInput) (*CustomRequestView, error) {
	if err := requireFlorist(a); err != nil {
		return nil, err
	}
	r, err := s.r.CustomRequests.Get(ctx, id)
	if err != nil || r.ShopID != a.ShopID {
		return nil, domain.ErrNotFound
	}
	if r.Status != domain.CustomRequestOpen && r.Status != domain.CustomRequestOffered && r.Status != domain.CustomRequestDeclinedByCustomer {
		return nil, domain.ErrBadTransition
	}
	if in.Price <= 0 || in.Price > 100_000_00 {
		return nil, domain.Validation(map[string]string{"price": "invalid"})
	}
	if in.PrepTimeMinutes < 0 || in.PrepTimeMinutes > 14*24*60 {
		return nil, domain.Validation(map[string]string{"prepTimeMinutes": "out_of_range"})
	}
	offer := domain.PriceOffer{Price: in.Price, Note: clean(in.Note, 500), PrepTimeMinutes: in.PrepTimeMinutes, CreatedAt: s.now()}
	if err := s.r.CustomRequests.Update(ctx, r.ID, bson.M{"$set": bson.M{"offer": offer, "status": domain.CustomRequestOffered, "updatedAt": s.now()}, "$push": bson.M{"offerHistory": offer}}); err != nil {
		return nil, err
	}
	if conv, err := s.r.Conversations.Get(ctx, r.ConversationID); err == nil {
		s.systemMessage(ctx, conv, "offer", "Price offer: "+money(in.Price, s.Cfg.BaseCurrency)+". "+offer.Note)
	}
	s.notify(ctx, r.CustomerID, NCustomOffer, "New price offer", "You received a price offer for "+r.Number+": "+money(in.Price, s.Cfg.BaseCurrency), map[string]string{"customRequestId": r.ID})
	return s.CustomRequest(ctx, a, id)
}

func (s *Service) RejectCustomRequest(ctx context.Context, a *Actor, id, reason string) (*CustomRequestView, error) {
	if err := requireFlorist(a); err != nil {
		return nil, err
	}
	r, err := s.r.CustomRequests.Get(ctx, id)
	if err != nil || r.ShopID != a.ShopID {
		return nil, domain.ErrNotFound
	}
	if r.Status == domain.CustomRequestAccepted || r.Status == domain.CustomRequestRejectedByFlorist || r.Status == domain.CustomRequestCancelled {
		return nil, domain.ErrBadTransition
	}
	if err := s.r.CustomRequests.Update(ctx, r.ID, bson.M{"$set": bson.M{"status": domain.CustomRequestRejectedByFlorist, "rejectReason": clean(reason, 500), "updatedAt": s.now()}}); err != nil {
		return nil, err
	}
	s.notify(ctx, r.CustomerID, NCustomOfferAnswer, "Request declined", "The florist declined custom request "+r.Number+".", map[string]string{"customRequestId": r.ID})
	return s.CustomRequest(ctx, a, id)
}

type AcceptOfferInput struct {
	Method        string           `json:"method"` // pickup | delivery
	Recipient     domain.Recipient `json:"recipient"`
	AddressID     string           `json:"addressId"`
	Address       *AddressInput    `json:"address"`
	PaymentMethod string           `json:"paymentMethod"` // card
}

type CustomOrderView struct {
	ID            string                `json:"id"`
	Number        string                `json:"number"`
	RequestID     string                `json:"requestId"`
	RequestNumber string                `json:"requestNumber,omitempty"`
	CustomerID    string                `json:"customerId"`
	CustomerName  string                `json:"customerName,omitempty"`
	ShopID        string                `json:"shopId"`
	ShopName      string                `json:"shopName"`
	Offer         domain.PriceOffer     `json:"offer"`
	Method        string                `json:"method"`
	Address       *domain.Address       `json:"address,omitempty"`
	Recipient     domain.Recipient      `json:"recipient"`
	Amount        int64                 `json:"amount"`
	Currency      string                `json:"currency"`
	PaymentMethod string                `json:"paymentMethod"`
	PaymentStatus string                `json:"paymentStatus"`
	Payment       *PaymentView          `json:"payment,omitempty"`
	Status        string                `json:"status"`
	History       []domain.StatusChange `json:"history"`
	CreatedAt     time.Time             `json:"createdAt"`
	UpdatedAt     time.Time             `json:"updatedAt"`
}

func (s *Service) customOrderView(ctx context.Context, o *domain.CustomBouquetOrder, forSeller bool) CustomOrderView {
	v := CustomOrderView{ID: o.ID, Number: o.Number, RequestID: o.RequestID, CustomerID: o.CustomerID, ShopID: o.ShopID, Offer: o.Offer, Method: o.Method,
		Address: o.Address, Recipient: o.Recipient, Amount: o.Amount, Currency: o.Currency, PaymentMethod: o.PaymentMethod, PaymentStatus: o.PaymentStatus,
		Status: o.Status, History: o.History, CreatedAt: o.CreatedAt, UpdatedAt: o.UpdatedAt}
	if sh, err := s.r.Shops.Get(ctx, o.ShopID); err == nil {
		v.ShopName = sh.Name
	}
	if r, err := s.r.CustomRequests.Get(ctx, o.RequestID); err == nil {
		v.RequestNumber = r.Number
	}
	if forSeller {
		if u, err := s.r.Users.Get(ctx, o.CustomerID); err == nil {
			v.CustomerName = fullName(u)
		}
	} else if p, err := s.r.Payments.Get(ctx, o.PaymentID); err == nil {
		v.Payment = paymentView(p)
	}
	if v.History == nil {
		v.History = []domain.StatusChange{}
	}
	return v
}

// AcceptOffer creates a separate Custom Bouquet Order with its own payment — never merged
// with the cart or a Master Order (FR-8.3). The shop owner is re-checked here (SAD §6.5).
func (s *Service) AcceptOffer(ctx context.Context, a *Actor, id string, in AcceptOfferInput) (*CustomOrderView, error) {
	if err := requireShopper(a); err != nil {
		return nil, err
	}
	r, err := s.r.CustomRequests.Get(ctx, id)
	if err != nil || r.CustomerID != a.UserID {
		return nil, domain.ErrNotFound
	}
	if r.Status != domain.CustomRequestOffered || r.Offer == nil {
		return nil, domain.ErrBadTransition
	}
	sh, err := s.r.Shops.Get(ctx, r.ShopID)
	if err != nil || sh.Status != domain.ShopActive {
		return nil, domain.ErrNotBuyable
	}
	if sh.OwnerID == a.UserID {
		return nil, domain.ErrOwnShop
	}
	if in.Method != domain.MethodPickup && in.Method != domain.MethodDelivery {
		return nil, domain.Validation(map[string]string{"method": "invalid"})
	}
	if in.PaymentMethod == "" {
		in.PaymentMethod = domain.PayCard
	}
	if in.PaymentMethod != domain.PayCard {
		return nil, domain.Validation(map[string]string{"paymentMethod": "not_allowed"}) // COD for custom orders: TBD-08
	}
	in.Recipient.Name, in.Recipient.Phone = clean(in.Recipient.Name, 80), normPhone(in.Recipient.Phone)
	u, _ := s.r.Users.Get(ctx, a.UserID)
	if in.Recipient.Name == "" && u != nil {
		in.Recipient.Name = fullName(u)
	}
	if in.Recipient.Phone == "" && u != nil {
		in.Recipient.Phone = u.Phone
	}
	var addr *domain.Address
	if in.Method == domain.MethodDelivery {
		addr, err = s.resolveAddress(ctx, a, &CheckoutInput{AddressID: in.AddressID, Address: in.Address})
		if err != nil {
			return nil, err
		}
	}
	now := s.now()
	co := domain.CustomBouquetOrder{ID: repository.NewID(), Number: s.number("CO"), RequestID: r.ID, CustomerID: a.UserID, ShopID: sh.ID, FloristID: sh.OwnerID,
		Offer: *r.Offer, Method: in.Method, Address: addr, Recipient: in.Recipient, Amount: r.Offer.Price, Currency: s.Cfg.BaseCurrency,
		PaymentMethod: in.PaymentMethod, PaymentStatus: domain.PaymentPending, Status: domain.CustomOrderAwaitingPayment,
		History: []domain.StatusChange{{Status: domain.CustomOrderAwaitingPayment, By: a.UserID, At: now}}, CreatedAt: now, UpdatedAt: now}
	pay := domain.Payment{ID: repository.NewID(), Purpose: domain.PaymentForCustomOrder, OrderID: co.ID, CustomerID: a.UserID, Method: domain.PayCard,
		Amount: co.Amount, Currency: co.Currency, Refunds: []domain.Refund{}, ProcessedEvents: []string{}, CreatedAt: now, UpdatedAt: now}
	ps, err := s.Payments.CreatePayment(ctx, adapters.PaymentRequest{PaymentID: pay.ID, Amount: co.Amount, Currency: co.Currency, Description: "Florist custom bouquet " + co.Number, ReturnURL: s.Cfg.WebURL + "/custom-orders/" + co.ID})
	if err != nil {
		return nil, domain.Errf(502, "payment_provider_error", "The payment provider is unavailable, try again")
	}
	pay.Provider, pay.ProviderRef, pay.CheckoutURL, pay.Status = s.Payments.Name(), ps.ProviderRef, ps.CheckoutURL, domain.PaymentPending
	co.PaymentID = pay.ID
	err = s.r.Store.WithTx(ctx, func(ctx context.Context) error {
		n, err := s.r.CustomRequests.UpdateWhere(ctx, bson.M{"_id": r.ID, "status": domain.CustomRequestOffered},
			bson.M{"$set": bson.M{"status": domain.CustomRequestAccepted, "customOrderId": co.ID, "updatedAt": now}})
		if err != nil {
			return err
		}
		if n == 0 {
			return domain.ErrBadTransition
		}
		if err := s.r.CustomOrders.Insert(ctx, &co); err != nil {
			return err
		}
		return s.r.Payments.Insert(ctx, &pay)
	})
	if err != nil {
		if repository.IsDuplicate(err) {
			return nil, domain.ErrBadTransition
		}
		return nil, err
	}
	if conv, err := s.r.Conversations.Get(ctx, r.ConversationID); err == nil {
		s.systemMessage(ctx, conv, "offer_accepted", "Offer accepted. Custom order "+co.Number+" created.")
	}
	s.notify(ctx, sh.OwnerID, NCustomOfferAnswer, "Offer accepted", "Your offer for "+r.Number+" was accepted. Waiting for payment.", map[string]string{"customOrderId": co.ID})
	v := s.customOrderView(ctx, &co, false)
	return &v, nil
}

// DeclineOffer: declining never creates a paid order (US-B21 #1). The florist may send a new offer.
func (s *Service) DeclineOffer(ctx context.Context, a *Actor, id string) (*CustomRequestView, error) {
	if err := requireShopper(a); err != nil {
		return nil, err
	}
	r, err := s.r.CustomRequests.Get(ctx, id)
	if err != nil || r.CustomerID != a.UserID {
		return nil, domain.ErrNotFound
	}
	if r.Status != domain.CustomRequestOffered {
		return nil, domain.ErrBadTransition
	}
	if err := s.r.CustomRequests.Update(ctx, r.ID, bson.M{"$set": bson.M{"status": domain.CustomRequestDeclinedByCustomer, "updatedAt": s.now()}}); err != nil {
		return nil, err
	}
	s.notify(ctx, r.FloristID, NCustomOfferAnswer, "Offer declined", "The customer declined your offer for "+r.Number+".", map[string]string{"customRequestId": r.ID})
	return s.CustomRequest(ctx, a, id)
}

func (s *Service) CancelCustomRequest(ctx context.Context, a *Actor, id string) (*CustomRequestView, error) {
	r, err := s.r.CustomRequests.Get(ctx, id)
	if err != nil || r.CustomerID != a.UserID {
		return nil, domain.ErrNotFound
	}
	if r.Status == domain.CustomRequestAccepted || r.Status == domain.CustomRequestCancelled {
		return nil, domain.ErrBadTransition
	}
	if err := s.r.CustomRequests.Update(ctx, r.ID, bson.M{"$set": bson.M{"status": domain.CustomRequestCancelled, "updatedAt": s.now()}}); err != nil {
		return nil, err
	}
	return s.CustomRequest(ctx, a, id)
}

func (s *Service) MyCustomOrders(ctx context.Context, a *Actor) ([]CustomOrderView, error) {
	if err := requireShopper(a); err != nil {
		return nil, err
	}
	list, err := s.r.CustomOrders.List(ctx, bson.M{"customerId": a.UserID}, datastore.FindOpts{Sort: []datastore.SortField{desc("createdAt")}, Limit: 100})
	if err != nil {
		return nil, err
	}
	out := []CustomOrderView{}
	for i := range list {
		out = append(out, s.customOrderView(ctx, &list[i], false))
	}
	return out, nil
}

func (s *Service) CustomOrder(ctx context.Context, a *Actor, id string) (*CustomOrderView, error) {
	o, err := s.r.CustomOrders.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if o.CustomerID == a.UserID {
		v := s.customOrderView(ctx, o, false)
		return &v, nil
	}
	if a.Has(domain.RoleFlorist) && o.ShopID == a.ShopID {
		v := s.customOrderView(ctx, o, true)
		return &v, nil
	}
	return nil, domain.ErrNotFound
}

func (s *Service) PayCustomOrder(ctx context.Context, a *Actor, id string) (*PaymentView, error) {
	o, err := s.r.CustomOrders.Get(ctx, id)
	if err != nil || o.CustomerID != a.UserID {
		return nil, domain.ErrNotFound
	}
	if o.Status != domain.CustomOrderAwaitingPayment {
		return nil, domain.ErrConflict
	}
	p, err := s.r.Payments.Get(ctx, o.PaymentID)
	if err != nil {
		return nil, err
	}
	return s.newSession(ctx, p, "Florist custom bouquet "+o.Number, s.Cfg.WebURL+"/custom-orders/"+o.ID)
}

// CancelCustomOrder: detailed rules are TBD-08; default — the customer may cancel until the
// florist starts preparing; a paid order is refunded in full.
func (s *Service) CancelCustomOrder(ctx context.Context, a *Actor, id string) (*CustomOrderView, error) {
	o, err := s.r.CustomOrders.Get(ctx, id)
	if err != nil || o.CustomerID != a.UserID {
		return nil, domain.ErrNotFound
	}
	if o.Status != domain.CustomOrderAwaitingPayment && o.Status != domain.CustomOrderPaid {
		return nil, domain.ErrCannotCancel
	}
	st := o.PaymentStatus
	if p, err := s.r.Payments.Get(ctx, o.PaymentID); err == nil {
		st = s.cancelPayment(ctx, p, "custom order cancelled")
	}
	now := s.now()
	if err := s.r.CustomOrders.Update(ctx, o.ID, bson.M{"$set": bson.M{"status": domain.CustomOrderCancelled, "paymentStatus": st, "updatedAt": now},
		"$push": bson.M{"history": domain.StatusChange{Status: domain.CustomOrderCancelled, By: a.UserID, At: now}}}); err != nil {
		return nil, err
	}
	s.notify(ctx, o.FloristID, NSuborderCancelled, "Custom order cancelled", "Custom order "+o.Number+" was cancelled.", map[string]string{"customOrderId": o.ID})
	return s.CustomOrder(ctx, a, id)
}

func (s *Service) SellerCustomOrders(ctx context.Context, a *Actor) ([]CustomOrderView, error) {
	if err := requireFlorist(a); err != nil {
		return nil, err
	}
	list, err := s.r.CustomOrders.List(ctx, bson.M{"shopId": a.ShopID, "status": bson.M{"$ne": domain.CustomOrderAwaitingPayment}}, datastore.FindOpts{Sort: []datastore.SortField{desc("updatedAt")}, Limit: 200})
	if err != nil {
		return nil, err
	}
	out := []CustomOrderView{}
	for i := range list {
		out = append(out, s.customOrderView(ctx, &list[i], true))
	}
	return out, nil
}

func (s *Service) UpdateCustomOrderStatus(ctx context.Context, a *Actor, id, to string) (*CustomOrderView, error) {
	if err := requireFlorist(a); err != nil {
		return nil, err
	}
	o, err := s.r.CustomOrders.Get(ctx, id)
	if err != nil || o.ShopID != a.ShopID {
		return nil, domain.ErrNotFound
	}
	if !domain.CanTransitionCustomOrder(o.Status, to) {
		return nil, domain.ErrBadTransition
	}
	now := s.now()
	n, err := s.r.CustomOrders.UpdateWhere(ctx, bson.M{"_id": o.ID, "status": o.Status}, bson.M{"$set": bson.M{"status": to, "updatedAt": now},
		"$push": bson.M{"history": domain.StatusChange{Status: to, By: a.UserID, At: now}}})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, domain.ErrBadTransition
	}
	if to == domain.CustomOrderCompleted {
		p := domain.SellerPayout{ID: repository.NewID(), CustomOrderID: o.ID, FloristID: o.FloristID, ShopID: o.ShopID, Gross: o.Amount,
			Commission: int64(float64(o.Amount)*s.Cfg.CommissionPercent/100 + 0.5), Currency: o.Currency, Method: o.PaymentMethod, Status: "recorded", CreatedAt: now}
		p.Net = p.Gross - p.Commission
		_ = s.r.Payouts.Insert(ctx, &p)
	}
	s.notify(ctx, o.CustomerID, NOrderStatus, "Custom order update", "Custom order "+o.Number+": "+to, map[string]string{"customOrderId": o.ID, "status": to})
	return s.CustomOrder(ctx, a, id)
}
