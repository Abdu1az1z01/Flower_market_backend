package service

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Abdu1az1z01/flower_market_backend/internal/adapters"
	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/repository"
)

// ---------- Payments & refunds (FR-5.1–5.6, NFR-3.4, SAD §6.4) ----------

// claimEvent records a provider event id once; false means it was already processed.
func (s *Service) claimEvent(ctx context.Context, repo interface {
	UpdateWhere(context.Context, bson.M, bson.M) (int64, error)
}, id, eventID string) (bool, error) {
	if eventID == "" {
		return false, errors.New("event id missing")
	}
	n, err := repo.UpdateWhere(ctx, bson.M{"_id": id, "processedEvents": bson.M{"$ne": eventID}},
		bson.M{"$push": bson.M{"processedEvents": bson.M{"$each": bson.A{eventID}, "$slice": -200}}})
	return n > 0, err
}

// HandlePaymentWebhook verifies and applies a provider callback exactly once.
func (s *Service) HandlePaymentWebhook(ctx context.Context, signature string, body []byte) error {
	ev, err := s.Payments.ParseWebhook(signature, body)
	if err != nil {
		s.securityEvent(ctx, "", "", "webhook_rejected", "", "payments: "+err.Error())
		return domain.Errf(400, "invalid_webhook", "Invalid webhook")
	}
	p, err := s.r.Payments.FindOne(ctx, bson.M{"providerRef": ev.ProviderRef})
	if err != nil {
		s.Log.Warn("payment webhook for unknown payment", "ref", ev.ProviderRef)
		return nil // acknowledge so the provider stops retrying
	}
	fresh, err := s.claimEvent(ctx, s.r.Payments, p.ID, ev.EventID)
	if err != nil || !fresh {
		return err // duplicate delivery → no second effect
	}
	now := s.now()
	switch ev.Type {
	case "payment.succeeded":
		n, err := s.r.Payments.UpdateWhere(ctx, bson.M{"_id": p.ID, "status": bson.M{"$in": bson.A{domain.PaymentPending, domain.PaymentFailed}}},
			bson.M{"$set": bson.M{"status": domain.PaymentPaid, "updatedAt": now}})
		if err != nil || n == 0 {
			return err
		}
		p.Status = domain.PaymentPaid
		return s.onPaid(ctx, p)
	case "payment.failed":
		_, err := s.r.Payments.UpdateWhere(ctx, bson.M{"_id": p.ID, "status": domain.PaymentPending}, bson.M{"$set": bson.M{"status": domain.PaymentFailed, "updatedAt": now}})
		if err != nil {
			return err
		}
		s.setPaymentStatusOnTarget(ctx, p, domain.PaymentFailed)
		s.notify(ctx, p.CustomerID, NPaymentFailed, "Payment failed", "The payment didn't go through. You can try again.", map[string]string{"orderId": p.OrderID, "purpose": p.Purpose})
	case "refund.succeeded", "refund.failed":
		st := "succeeded"
		if ev.Type == "refund.failed" {
			st = "failed"
		}
		for i := range p.Refunds {
			if p.Refunds[i].ProviderRef == ev.RefundRef {
				p.Refunds[i].Status = st
				p.Refunds[i].CompletedAt = &now
			}
		}
		set := bson.M{"refunds": p.Refunds, "updatedAt": now}
		if st == "succeeded" {
			set["status"] = domain.PaymentRefunded
		}
		if err := s.r.Payments.Update(ctx, p.ID, bson.M{"$set": set}); err != nil {
			return err
		}
		if st == "succeeded" {
			s.setPaymentStatusOnTarget(ctx, p, domain.PaymentRefunded)
			s.notify(ctx, p.CustomerID, NRefund, "Refund completed", money(p.Amount, p.Currency)+" was refunded.", map[string]string{"orderId": p.OrderID})
		} else {
			s.notifyAdmins(ctx, domain.PermOrders, NRefund, "Refund failed", "A refund failed and needs attention.", map[string]string{"paymentId": p.ID})
		}
	}
	return nil
}

func (s *Service) setPaymentStatusOnTarget(ctx context.Context, p *domain.Payment, st string) {
	set := bson.M{"$set": bson.M{"paymentStatus": st, "updatedAt": s.now()}}
	if p.Purpose == domain.PaymentForCustomOrder {
		_ = s.r.CustomOrders.Update(ctx, p.OrderID, set)
		return
	}
	_ = s.r.Orders.Update(ctx, p.OrderID, set)
}

// onPaid confirms the order (or custom order). A payment for an order that was cancelled
// meanwhile is refunded straight away.
func (s *Service) onPaid(ctx context.Context, p *domain.Payment) error {
	now := s.now()
	if p.Purpose == domain.PaymentForCustomOrder {
		co, err := s.r.CustomOrders.Get(ctx, p.OrderID)
		if err != nil {
			return err
		}
		if co.Status == domain.CustomOrderCancelled {
			s.cancelPayment(ctx, p, "custom order was cancelled before payment arrived")
			return nil
		}
		n, err := s.r.CustomOrders.UpdateWhere(ctx, bson.M{"_id": co.ID, "status": domain.CustomOrderAwaitingPayment}, bson.M{
			"$set":  bson.M{"status": domain.CustomOrderPaid, "paymentStatus": domain.PaymentPaid, "updatedAt": now},
			"$push": bson.M{"history": domain.StatusChange{Status: domain.CustomOrderPaid, By: "payment", At: now}}})
		if err == nil && n > 0 {
			s.notify(ctx, co.FloristID, NNewSuborder, "Custom order paid", "Custom order "+co.Number+" is paid. You can start preparing.", map[string]string{"customOrderId": co.ID})
			s.notify(ctx, co.CustomerID, NPaymentPaid, "Payment received", "Custom order "+co.Number+" is paid.", map[string]string{"customOrderId": co.ID})
		}
		return err
	}
	o, err := s.r.Orders.Get(ctx, p.OrderID)
	if err != nil {
		return err
	}
	if o.Status == domain.OrderCancelled {
		st := s.cancelPayment(ctx, p, "order was cancelled before payment arrived")
		_ = s.r.Orders.Update(ctx, o.ID, bson.M{"$set": bson.M{"paymentStatus": st}})
		return nil
	}
	n, err := s.r.Orders.UpdateWhere(ctx, bson.M{"_id": o.ID, "confirmedAt": nil}, bson.M{"$set": bson.M{"paymentStatus": domain.PaymentPaid, "confirmedAt": now, "updatedAt": now}})
	if err != nil {
		return err
	}
	if n > 0 {
		o.ConfirmedAt = &now
		s.notify(ctx, o.CustomerID, NPaymentPaid, "Payment received", "Order "+o.Number+" is paid and confirmed.", map[string]string{"orderId": o.ID})
		s.onOrderConfirmed(ctx, o)
		_, err = s.recompute(ctx, o.ID)
	}
	return err
}

// cancelPayment ends a payment when its order is cancelled and returns the new status:
// unpaid → cancelled; COD not collected → cancelled; paid online → full refund requested.
func (s *Service) cancelPayment(ctx context.Context, p *domain.Payment, reason string) string {
	now := s.now()
	switch p.Status {
	case domain.PaymentPending, domain.PaymentFailed, domain.PaymentAwaitingCash:
		_ = s.r.Payments.Update(ctx, p.ID, bson.M{"$set": bson.M{"status": domain.PaymentCancelled, "updatedAt": now}})
		return domain.PaymentCancelled
	case domain.PaymentPaid:
		if p.Method == domain.PayCOD {
			// cash already collected by the courier: refund handling is operational (TBD-03)
			_ = s.r.Orders.Update(ctx, p.OrderID, bson.M{"$set": bson.M{"refundReviewRequired": true}})
			return domain.PaymentPaid
		}
		res, err := s.Payments.Refund(ctx, p.ProviderRef, p.Amount, reason)
		if err != nil {
			s.Log.Error("refund request failed", "err", err, "payment", p.ID)
			s.notifyAdmins(ctx, domain.PermOrders, NRefund, "Refund needs attention", "Automatic refund failed for a cancelled order.", map[string]string{"paymentId": p.ID})
			return domain.PaymentPaid
		}
		r := domain.Refund{ID: repository.NewID(), ProviderRef: res.ProviderRef, Amount: p.Amount, Status: "pending", Reason: reason, CreatedAt: now}
		_ = s.r.Payments.Update(ctx, p.ID, bson.M{"$set": bson.M{"status": domain.PaymentRefundPending, "updatedAt": now}, "$push": bson.M{"refunds": r}})
		s.notify(ctx, p.CustomerID, NRefund, "Refund started", money(p.Amount, p.Currency)+" will be returned once the provider confirms.", map[string]string{"orderId": p.OrderID})
		return domain.PaymentRefundPending
	}
	return p.Status
}

// RetryPayment opens a new checkout session for an unpaid order.
func (s *Service) RetryPayment(ctx context.Context, a *Actor, orderID string) (*PaymentView, error) {
	o, err := s.myOrder(ctx, a, orderID)
	if err != nil {
		return nil, err
	}
	if o.Status != domain.OrderPending || o.PaymentMethod != domain.PayCard {
		return nil, domain.ErrConflict
	}
	p, err := s.r.Payments.Get(ctx, o.PaymentID)
	if err != nil {
		return nil, err
	}
	return s.newSession(ctx, p, "Florist order "+o.Number, s.Cfg.WebURL+"/orders/"+o.ID)
}

func (s *Service) newSession(ctx context.Context, p *domain.Payment, desc, ret string) (*PaymentView, error) {
	if p.Status != domain.PaymentPending && p.Status != domain.PaymentFailed {
		return nil, domain.ErrConflict
	}
	ps, err := s.Payments.CreatePayment(ctx, adapters.PaymentRequest{PaymentID: p.ID, Amount: p.Amount, Currency: p.Currency, Description: desc, ReturnURL: ret})
	if err != nil {
		return nil, domain.Errf(502, "payment_provider_error", "The payment provider is unavailable, try again")
	}
	if err := s.r.Payments.Update(ctx, p.ID, bson.M{"$set": bson.M{"providerRef": ps.ProviderRef, "checkoutUrl": ps.CheckoutURL, "status": domain.PaymentPending, "updatedAt": s.now()}}); err != nil {
		return nil, err
	}
	p.ProviderRef, p.CheckoutURL, p.Status = ps.ProviderRef, ps.CheckoutURL, domain.PaymentPending
	s.setPaymentStatusOnTarget(ctx, p, domain.PaymentPending)
	return paymentView(p), nil
}

// PaymentByID is used by the dev checkout simulator.
func (s *Service) PaymentByID(ctx context.Context, id string) (*domain.Payment, error) {
	return s.r.Payments.Get(ctx, id)
}

// ---------- delivery partner events (FR-4.7–4.11, FR-5.3) ----------

// HandleDeliveryWebhook applies a verified partner event exactly once.
func (s *Service) HandleDeliveryWebhook(ctx context.Context, signature string, body []byte) error {
	ev, err := s.Delivery.ParseWebhook(signature, body)
	if err != nil {
		s.securityEvent(ctx, "", "", "webhook_rejected", "", "delivery: "+err.Error())
		return domain.Errf(400, "invalid_webhook", "Invalid webhook")
	}
	return s.applyDeliveryEvent(ctx, ev)
}

func (s *Service) applyDeliveryEvent(ctx context.Context, ev adapters.DeliveryEvent) error {
	d, err := s.r.Deliveries.FindOne(ctx, bson.M{"providerRef": ev.ProviderRef})
	if err != nil {
		s.Log.Warn("delivery webhook for unknown job", "ref", ev.ProviderRef)
		return nil
	}
	if d.Status == domain.DeliveryCancelled {
		return nil
	}
	// the courier may only collect after dispatch, i.e. after every suborder is Ready (FR-4.8)
	if (ev.Type == "stop.collected" || ev.Type == "out_for_delivery" || ev.Type == "delivered") && d.Status == domain.DeliveryBooked {
		return domain.Errf(409, "courier_not_dispatched", "Courier can't collect before every shop is ready")
	}
	fresh, err := s.claimEvent(ctx, s.r.Deliveries, d.ID, ev.EventID)
	if err != nil || !fresh {
		return err
	}
	now := s.now()
	set := bson.M{"updatedAt": now}
	if ev.Location != nil {
		set["courierLocation"] = ev.Location
	}
	if ev.ETA != nil {
		set["eta"] = ev.ETA
	}
	o, err := s.r.Orders.Get(ctx, d.MasterOrderID)
	if err != nil {
		return err
	}
	switch ev.Type {
	case "courier.assigned", "location":
		if ev.Type == "courier.assigned" && d.Status == domain.DeliveryBooked {
			set["status"] = domain.DeliveryCourierAssigned
		}
	case "stop.collected":
		allCollected := true
		for i := range d.Stops {
			if d.Stops[i].SuborderID == ev.SuborderID && d.Stops[i].CollectedAt == nil {
				d.Stops[i].CollectedAt = &now
			}
			if d.Stops[i].CollectedAt == nil {
				allCollected = false
			}
		}
		set["stops"] = d.Stops
		set["status"] = domain.DeliveryCollecting
		if allCollected {
			set["status"] = domain.DeliveryOutForDelivery
		}
		if so, err := s.r.Suborders.Get(ctx, ev.SuborderID); err == nil && so.MasterOrderID == o.ID && so.Status == domain.SubReady {
			_ = s.setSuborderStatus(ctx, so, domain.SubPickedUp, domain.ActorCourier, "collected by courier")
		}
	case "out_for_delivery":
		set["status"] = domain.DeliveryOutForDelivery
	case "delivered":
		set["status"] = domain.DeliveryDelivered
		subs, _ := s.r.SubordersOf(ctx, o.ID)
		for i := range subs {
			if subs[i].Status == domain.SubPickedUp || subs[i].Status == domain.SubReady {
				if subs[i].Status == domain.SubReady {
					_ = s.setSuborderStatus(ctx, &subs[i], domain.SubPickedUp, domain.ActorCourier, "")
				}
				_ = s.setSuborderStatus(ctx, &subs[i], domain.SubCompleted, domain.ActorCourier, "delivered")
			}
		}
		if o.PaymentMethod == domain.PayCOD && !d.CODCollected {
			// cash handed to the courier at delivery is confirmed by the trusted partner event
			s.markCODCollected(ctx, d, o)
			set["codCollected"] = true
		}
	case "cod.collected":
		if !d.CODCollected {
			s.markCODCollected(ctx, d, o)
			set["codCollected"] = true
		}
	case "failed":
		set["status"] = domain.DeliveryFailed
		s.notifyAdmins(ctx, domain.PermOrders, NOrderStatus, "Delivery failed", "Delivery for order "+o.Number+" failed.", map[string]string{"orderId": o.ID})
	}
	if err := s.r.Deliveries.Update(ctx, d.ID, bson.M{"$set": set}); err != nil {
		return err
	}
	_, err = s.recompute(ctx, o.ID)
	return err
}

func (s *Service) markCODCollected(ctx context.Context, d *domain.Delivery, o *domain.Order) {
	now := s.now()
	if o.PaymentID != "" {
		_, _ = s.r.Payments.UpdateWhere(ctx, bson.M{"_id": o.PaymentID, "status": domain.PaymentAwaitingCash}, bson.M{"$set": bson.M{"status": domain.PaymentPaid, "updatedAt": now}})
	}
	_ = s.r.Orders.Update(ctx, o.ID, bson.M{"$set": bson.M{"paymentStatus": domain.PaymentPaid, "updatedAt": now}})
}

// DeliveryRefOf helps the dev simulator find the partner reference of an order.
func (s *Service) DeliveryRefOf(ctx context.Context, orderID string) (*domain.Delivery, error) {
	return s.r.DeliveryOf(ctx, orderID)
}
