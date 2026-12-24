package domain

// Status rules for Master Orders and Suborders (SRS §3.6).
//
// The documents agree on the statuses; the detailed transition matrix, timeouts and
// exceptions are TBD-07. The matrix below is the implementation default and is
// intentionally strict: anything not listed is rejected with invalid_status_transition.

// Who may move a suborder from one status to another.
const (
	ActorFlorist  = "florist"
	ActorCustomer = "customer"
	ActorCourier  = "courier" // delivery partner event
	ActorSystem   = "system"
)

type transition struct{ from, to, method, actor string }

// suborderTransitions: method "" = both delivery and pickup.
var suborderTransitions = []transition{
	{SubPending, SubAccepted, "", ActorFlorist},
	{SubAccepted, SubPreparing, "", ActorFlorist},
	{SubPending, SubPreparing, "", ActorFlorist}, // accept + start in one step
	{SubPreparing, SubReady, "", ActorFlorist},
	// Delivery: the courier collects after every suborder is Ready (FR-4.8).
	{SubReady, SubPickedUp, MethodDelivery, ActorCourier},
	{SubPickedUp, SubCompleted, MethodDelivery, ActorCourier},
	// Pickup: the florist hands the bouquet to the customer at the shop.
	{SubReady, SubPickedUp, MethodPickup, ActorFlorist},
	{SubPickedUp, SubCompleted, MethodPickup, ActorSystem},
}

// CanTransitionSuborder checks the default matrix. Cancellation is handled separately.
func CanTransitionSuborder(from, to, method, actor string) bool {
	for _, t := range suborderTransitions {
		if t.from == from && t.to == to && (t.method == "" || t.method == method) && t.actor == actor {
			return true
		}
	}
	return false
}

// SuborderFinal reports whether no further changes are possible.
func SuborderFinal(s string) bool { return s == SubCompleted || s == SubCancelled }

// AggregateOrderStatus derives the Master Order status from its suborders and delivery
// (SRS §3.6: "Master Order status is aggregated from suborders and delivery").
//
//   - all suborders cancelled                       → cancelled
//   - not yet confirmed (online payment pending)    → pending
//   - Delivery: delivery delivered                  → delivered
//     delivery collecting / out for delivery       → out_for_delivery
//     every active suborder Ready                  → ready_for_pickup (courier may collect)
//   - Pickup:   every active suborder completed     → delivered (received in every shop)
//     every active suborder Ready or later         → ready_for_pickup
//   - any active suborder accepted/preparing/ready  → preparing
//   - otherwise                                     → confirmed
func AggregateOrderStatus(confirmed bool, method string, subs []string, deliveryStatus string) string {
	active := make([]string, 0, len(subs))
	for _, s := range subs {
		if s != SubCancelled {
			active = append(active, s)
		}
	}
	if len(active) == 0 {
		return OrderCancelled
	}
	if !confirmed {
		return OrderPending
	}
	all := func(ok func(string) bool) bool {
		for _, s := range active {
			if !ok(s) {
				return false
			}
		}
		return true
	}
	anyOf := func(ok func(string) bool) bool {
		for _, s := range active {
			if ok(s) {
				return true
			}
		}
		return false
	}
	readyOrLater := func(s string) bool { return s == SubReady || s == SubPickedUp || s == SubCompleted }
	if method == MethodDelivery {
		switch deliveryStatus {
		case DeliveryDelivered:
			return OrderDelivered
		case DeliveryCollecting, DeliveryOutForDelivery:
			return OrderOutForDelivery
		}
		if all(readyOrLater) {
			return OrderReadyForPickup
		}
	} else {
		if all(func(s string) bool { return s == SubCompleted }) {
			return OrderDelivered
		}
		if all(readyOrLater) {
			return OrderReadyForPickup
		}
	}
	if anyOf(func(s string) bool { return s != SubPending }) {
		return OrderPreparing
	}
	return OrderConfirmed
}

// OrderCancellableByCustomer: any time before delivery (FR-5.8). After the courier
// collected the parts the cancellation needs the delivery partner (TBD-03): we reject
// it here so support can coordinate it manually.
func OrderCancellableByCustomer(o *Order) bool {
	switch o.Status {
	case OrderDelivered, OrderCancelled, OrderOutForDelivery:
		return false
	}
	return true
}

// Custom bouquet order transitions by the florist (TBD-08 minimal lifecycle).
func CanTransitionCustomOrder(from, to string) bool {
	switch from + ">" + to {
	case CustomOrderPaid + ">" + CustomOrderPreparing,
		CustomOrderPreparing + ">" + CustomOrderReady,
		CustomOrderReady + ">" + CustomOrderCompleted:
		return true
	}
	return false
}
