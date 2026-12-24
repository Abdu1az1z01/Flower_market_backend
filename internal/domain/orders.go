package domain

import "time"

// ---------- orders (SRS §3.4–3.6) ----------

const (
	MethodDelivery = "delivery"
	MethodPickup   = "pickup"

	PayCard = "card" // online payment through the payment provider
	PayCOD  = "cod"  // cash collected by the delivery courier
)

// Master Order statuses (SRS §3.6).
const (
	OrderPending        = "pending"
	OrderConfirmed      = "confirmed"
	OrderPreparing      = "preparing"
	OrderReadyForPickup = "ready_for_pickup"
	OrderOutForDelivery = "out_for_delivery"
	OrderDelivered      = "delivered"
	OrderCancelled      = "cancelled"
)

// Suborder statuses (SRS §3.6).
const (
	SubPending   = "pending"
	SubAccepted  = "accepted"
	SubPreparing = "preparing"
	SubReady     = "ready"
	SubPickedUp  = "picked_up"
	SubCompleted = "completed"
	SubCancelled = "cancelled"
)

// Payment statuses.
const (
	PaymentPending       = "pending"       // online payment created, waiting for provider
	PaymentAwaitingCash  = "awaiting_cash" // COD: courier collects on delivery
	PaymentPaid          = "paid"
	PaymentFailed        = "failed"
	PaymentRefundPending = "refund_pending" // refund requested, waiting for provider confirmation
	PaymentRefunded      = "refunded"
	PaymentCancelled     = "cancelled" // unpaid order cancelled / COD order cancelled before delivery
)

type Recipient struct {
	Name  string `bson:"name" json:"name"`
	Phone string `bson:"phone" json:"phone"`
}

type TimeWindow struct {
	From time.Time `bson:"from" json:"from"`
	To   time.Time `bson:"to" json:"to"`
}

type Order struct {
	ID             string      `bson:"_id"`
	Number         string      `bson:"number"` // human friendly, e.g. FS-20261224-4821
	CustomerID     string      `bson:"customerId"`
	IdempotencyKey string      `bson:"idempotencyKey,omitempty"`
	Method         string      `bson:"method"`
	Recipient      Recipient   `bson:"recipient"`
	Address        *Address    `bson:"address,omitempty"` // snapshot for delivery
	DeliveryWindow *TimeWindow `bson:"deliveryWindow,omitempty"`
	Comment        string      `bson:"comment,omitempty"`
	CardMessage    string      `bson:"cardMessage,omitempty"`
	Currency       string      `bson:"currency"` // charge currency
	Subtotal       int64       `bson:"subtotal"`
	DeliveryFee    int64       `bson:"deliveryFee"`
	Total          int64       `bson:"total"`
	PaymentMethod  string      `bson:"paymentMethod"`
	PaymentStatus  string      `bson:"paymentStatus"`
	PaymentID      string      `bson:"paymentId,omitempty"`
	Status         string      `bson:"status"`
	ShopIDs        []string    `bson:"shopIds"`
	SuborderIDs    []string    `bson:"suborderIds"`
	DeliveryID     string      `bson:"deliveryId,omitempty"`
	// DecisionRequired is set when a florist can't fulfil a suborder (FR-5.9).
	DecisionRequired *Unfulfillable `bson:"decisionRequired,omitempty"`
	// RefundReviewRequired marks partial cancellations: partial refunds are TBD (FR-5.7).
	RefundReviewRequired bool       `bson:"refundReviewRequired"`
	CancelReason         string     `bson:"cancelReason,omitempty"`
	CancelledBy          string     `bson:"cancelledBy,omitempty"`
	CreatedAt            time.Time  `bson:"createdAt"`
	UpdatedAt            time.Time  `bson:"updatedAt"`
	ConfirmedAt          *time.Time `bson:"confirmedAt,omitempty"`
	DeliveredAt          *time.Time `bson:"deliveredAt,omitempty"`
	CancelledAt          *time.Time `bson:"cancelledAt,omitempty"`
}

type Unfulfillable struct {
	SuborderID string    `bson:"suborderId" json:"suborderId"`
	ShopID     string    `bson:"shopId" json:"shopId"`
	Reason     string    `bson:"reason" json:"reason"`
	At         time.Time `bson:"at" json:"at"`
}

// SuborderItem is a snapshot taken at checkout (SAD §5.3).
type SuborderItem struct {
	ProductID       string `bson:"productId" json:"productId"`
	VariantID       string `bson:"variantId" json:"variantId"`
	ProductName     string `bson:"productName" json:"productName"`
	VariantName     string `bson:"variantName" json:"variantName"`
	Size            string `bson:"size" json:"size"`
	ImageKey        string `bson:"imageKey,omitempty" json:"-"`
	UnitPrice       int64  `bson:"unitPrice" json:"unitPrice"` // before discount
	DiscountPercent int    `bson:"discountPercent" json:"discountPercent"`
	FinalUnitPrice  int64  `bson:"finalUnitPrice" json:"finalUnitPrice"`
	Quantity        int    `bson:"quantity" json:"quantity"`
	LineTotal       int64  `bson:"lineTotal" json:"lineTotal"`
}

type StatusChange struct {
	Status string    `bson:"status" json:"status"`
	By     string    `bson:"by" json:"by"` // user id or "system" / "courier"
	At     time.Time `bson:"at" json:"at"`
	Note   string    `bson:"note,omitempty" json:"note,omitempty"`
}

type Suborder struct {
	ID            string         `bson:"_id"`
	Number        string         `bson:"number"` // SO-…
	MasterOrderID string         `bson:"masterOrderId"`
	OrderNumber   string         `bson:"orderNumber"`
	CustomerID    string         `bson:"customerId"`
	ShopID        string         `bson:"shopId"`
	SellerID      string         `bson:"sellerId"`
	ShopName      string         `bson:"shopName"`
	Method        string         `bson:"method"`
	Items         []SuborderItem `bson:"items"`
	Subtotal      int64          `bson:"subtotal"`
	PickupSlot    *TimeWindow    `bson:"pickupSlot,omitempty"`
	Status        string         `bson:"status"`
	History       []StatusChange `bson:"history"`
	// VisibleToSeller turns true once the master order is confirmed (paid or COD).
	VisibleToSeller bool           `bson:"visibleToSeller"`
	Unfulfillable   *Unfulfillable `bson:"unfulfillable,omitempty"`
	ConversationID  string         `bson:"conversationId,omitempty"`
	CreatedAt       time.Time      `bson:"createdAt"`
	UpdatedAt       time.Time      `bson:"updatedAt"`
}

// ---------- delivery ----------

const (
	DeliveryBooked          = "booked"           // quote accepted, waiting for every suborder to be Ready
	DeliveryCourierAssigned = "courier_assigned" // all Ready → courier dispatched to collect
	DeliveryCollecting      = "collecting"       // courier visiting shops
	DeliveryOutForDelivery  = "out_for_delivery" // all parts collected
	DeliveryDelivered       = "delivered"
	DeliveryCancelled       = "cancelled"
	DeliveryFailed          = "failed"
)

type DeliveryStop struct {
	ShopID      string     `bson:"shopId" json:"shopId"`
	SuborderID  string     `bson:"suborderId" json:"suborderId"`
	Address     string     `bson:"address" json:"address"`
	Location    *GeoPoint  `bson:"location,omitempty" json:"location,omitempty"`
	CollectedAt *time.Time `bson:"collectedAt,omitempty" json:"collectedAt,omitempty"`
}

type Delivery struct {
	ID                string         `bson:"_id"`
	MasterOrderID     string         `bson:"masterOrderId"` // unique
	Provider          string         `bson:"provider"`
	ProviderRef       string         `bson:"providerRef"`
	Status            string         `bson:"status"`
	Fee               int64          `bson:"fee"`
	Currency          string         `bson:"currency"`
	DistanceKm        float64        `bson:"distanceKm"`
	Stops             []DeliveryStop `bson:"stops"`
	Dropoff           Address        `bson:"dropoff"`
	ETA               *time.Time     `bson:"eta,omitempty"`
	CourierLocation   *GeoPoint      `bson:"courierLocation,omitempty"`
	Route             []GeoPoint     `bson:"route,omitempty"`
	TrackingAvailable bool           `bson:"trackingAvailable"`
	CODAmount         int64          `bson:"codAmount"`
	CODCollected      bool           `bson:"codCollected"`
	// ProcessedEvents makes partner callbacks idempotent (NFR-3.4).
	ProcessedEvents []string  `bson:"processedEvents"`
	CreatedAt       time.Time `bson:"createdAt"`
	UpdatedAt       time.Time `bson:"updatedAt"`
}

// ---------- payments ----------

type Refund struct {
	ID          string     `bson:"id" json:"id"`
	ProviderRef string     `bson:"providerRef" json:"providerRef"`
	Amount      int64      `bson:"amount" json:"amount"`
	Status      string     `bson:"status" json:"status"` // pending | succeeded | failed
	Reason      string     `bson:"reason" json:"reason"`
	CreatedAt   time.Time  `bson:"createdAt" json:"createdAt"`
	CompletedAt *time.Time `bson:"completedAt,omitempty" json:"completedAt,omitempty"`
}

const (
	PaymentForOrder       = "order"
	PaymentForCustomOrder = "custom_order"
)

// Payment never stores card details (FR-5.4).
type Payment struct {
	ID          string   `bson:"_id"`
	Purpose     string   `bson:"purpose"` // order | custom_order
	OrderID     string   `bson:"orderId"` // master order or custom bouquet order
	CustomerID  string   `bson:"customerId"`
	Provider    string   `bson:"provider"`
	ProviderRef string   `bson:"providerRef"`
	Method      string   `bson:"method"`
	Amount      int64    `bson:"amount"`
	Currency    string   `bson:"currency"`
	Status      string   `bson:"status"`
	CheckoutURL string   `bson:"checkoutUrl,omitempty"`
	Refunds     []Refund `bson:"refunds"`
	// ProcessedEvents makes provider callbacks idempotent (NFR-3.4).
	ProcessedEvents []string  `bson:"processedEvents"`
	CreatedAt       time.Time `bson:"createdAt"`
	UpdatedAt       time.Time `bson:"updatedAt"`
}

// SellerPayout records what is owed to a florist; actual settlement is TBD (FR-5.5).
type SellerPayout struct {
	ID            string    `bson:"_id"`
	SuborderID    string    `bson:"suborderId"` // unique
	CustomOrderID string    `bson:"customOrderId,omitempty"`
	FloristID     string    `bson:"floristId"`
	ShopID        string    `bson:"shopId"`
	Gross         int64     `bson:"gross"`
	Commission    int64     `bson:"commission"`
	Net           int64     `bson:"net"`
	Currency      string    `bson:"currency"`
	Method        string    `bson:"method"`
	Status        string    `bson:"status"` // recorded (settlement TBD)
	CreatedAt     time.Time `bson:"createdAt"`
}

// ---------- reviews, reports, appeals ----------

type Review struct {
	ID         string    `bson:"_id"`
	CustomerID string    `bson:"customerId"`
	AuthorName string    `bson:"authorName"`
	ProductID  string    `bson:"productId"`
	ShopID     string    `bson:"shopId"`
	SuborderID string    `bson:"suborderId"`
	Rating     int       `bson:"rating"`
	Text       string    `bson:"text"`
	Hidden     bool      `bson:"hidden"` // removed by moderation
	CreatedAt  time.Time `bson:"createdAt"`
}

const (
	TargetProduct = "product"
	TargetShop    = "shop"
	TargetUser    = "user"
	TargetReview  = "review"

	ReportOpen      = "open"
	ReportResolved  = "resolved"
	ReportDismissed = "dismissed"
)

type Report struct {
	ID         string     `bson:"_id"`
	ReporterID string     `bson:"reporterId"`
	TargetType string     `bson:"targetType"`
	TargetID   string     `bson:"targetId"`
	Reason     string     `bson:"reason"`
	Details    string     `bson:"details"`
	Status     string     `bson:"status"`
	Decision   string     `bson:"decision,omitempty"`
	Action     string     `bson:"action,omitempty"` // sanction applied, if any
	ReviewerID string     `bson:"reviewerId,omitempty"`
	ResolvedAt *time.Time `bson:"resolvedAt,omitempty"`
	CreatedAt  time.Time  `bson:"createdAt"`
}

const (
	AppealAccount = "account"
	AppealShop    = "shop"

	AppealPending  = "pending"
	AppealApproved = "approved"
	AppealRejected = "rejected"
)

type Appeal struct {
	ID         string     `bson:"_id"`
	UserID     string     `bson:"userId"`
	TargetType string     `bson:"targetType"` // account | shop
	TargetID   string     `bson:"targetId"`
	Reason     string     `bson:"reason"`
	Status     string     `bson:"status"`
	ReviewerID string     `bson:"reviewerId,omitempty"`
	Decision   string     `bson:"decision,omitempty"`
	DecidedAt  *time.Time `bson:"decidedAt,omitempty"`
	CreatedAt  time.Time  `bson:"createdAt"`
}

// ---------- custom bouquets (FR-8) ----------

const (
	CustomRequestOpen               = "open"      // waiting for florist
	CustomRequestOffered            = "offered"   // price offer sent
	CustomRequestAccepted           = "accepted"  // customer accepted → custom order created
	CustomRequestDeclinedByCustomer = "declined"  // customer declined the offer
	CustomRequestRejectedByFlorist  = "rejected"  // florist declined the request
	CustomRequestCancelled          = "cancelled" // customer withdrew
)

type PriceOffer struct {
	Price           int64     `bson:"price" json:"price"`
	Note            string    `bson:"note" json:"note"`
	PrepTimeMinutes int       `bson:"prepTimeMinutes" json:"prepTimeMinutes"`
	CreatedAt       time.Time `bson:"createdAt" json:"createdAt"`
}

type CustomBouquetRequest struct {
	ID             string       `bson:"_id"`
	Number         string       `bson:"number"` // CB-…
	CustomerID     string       `bson:"customerId"`
	ShopID         string       `bson:"shopId"`
	FloristID      string       `bson:"floristId"`
	Occasion       string       `bson:"occasion"`
	FlowerTypes    []string     `bson:"flowerTypes"`
	Colors         []string     `bson:"colors"`
	Composition    string       `bson:"composition"`
	BudgetMin      int64        `bson:"budgetMin"`
	BudgetMax      int64        `bson:"budgetMax"`
	Notes          string       `bson:"notes"`
	ReferenceKeys  []string     `bson:"referenceKeys"`
	Status         string       `bson:"status"`
	Offer          *PriceOffer  `bson:"offer,omitempty"`
	OfferHistory   []PriceOffer `bson:"offerHistory"`
	RejectReason   string       `bson:"rejectReason,omitempty"`
	ConversationID string       `bson:"conversationId"`
	CustomOrderID  string       `bson:"customOrderId,omitempty"`
	CreatedAt      time.Time    `bson:"createdAt"`
	UpdatedAt      time.Time    `bson:"updatedAt"`
}

// Custom bouquet order statuses. Detailed fulfilment rules are TBD (TBD-08);
// this is the minimal lifecycle agreed in the documents.
const (
	CustomOrderAwaitingPayment = "awaiting_payment"
	CustomOrderPaid            = "paid"
	CustomOrderPreparing       = "preparing"
	CustomOrderReady           = "ready"
	CustomOrderCompleted       = "completed"
	CustomOrderCancelled       = "cancelled"
)

type CustomBouquetOrder struct {
	ID            string         `bson:"_id"`
	Number        string         `bson:"number"`
	RequestID     string         `bson:"requestId"` // unique
	CustomerID    string         `bson:"customerId"`
	ShopID        string         `bson:"shopId"`
	FloristID     string         `bson:"floristId"`
	Offer         PriceOffer     `bson:"offer"`
	Method        string         `bson:"method"` // pickup | delivery (delivery by the shop; TBD-08)
	Address       *Address       `bson:"address,omitempty"`
	Recipient     Recipient      `bson:"recipient"`
	Amount        int64          `bson:"amount"`
	Currency      string         `bson:"currency"`
	PaymentMethod string         `bson:"paymentMethod"`
	PaymentStatus string         `bson:"paymentStatus"`
	PaymentID     string         `bson:"paymentId,omitempty"`
	Status        string         `bson:"status"`
	History       []StatusChange `bson:"history"`
	CreatedAt     time.Time      `bson:"createdAt"`
	UpdatedAt     time.Time      `bson:"updatedAt"`
}

// ---------- chat ----------

const (
	ConvOrder         = "order"          // regular order (one per suborder)
	ConvCustomRequest = "custom_request" // custom bouquet request
)

type Conversation struct {
	ID             string     `bson:"_id"`
	CustomerID     string     `bson:"customerId"`
	FloristID      string     `bson:"floristId"`
	ShopID         string     `bson:"shopId"`
	ContextType    string     `bson:"contextType"`
	ContextID      string     `bson:"contextId"`
	Title          string     `bson:"title"`
	LastMessage    string     `bson:"lastMessage"`
	LastMessageAt  *time.Time `bson:"lastMessageAt,omitempty"`
	CustomerReadAt *time.Time `bson:"customerReadAt,omitempty"`
	FloristReadAt  *time.Time `bson:"floristReadAt,omitempty"`
	CreatedAt      time.Time  `bson:"createdAt"`
}

type Message struct {
	ID             string    `bson:"_id"`
	ConversationID string    `bson:"conversationId"`
	SenderID       string    `bson:"senderId"`
	SenderRole     string    `bson:"senderRole"` // customer | florist | system
	Kind           string    `bson:"kind"`       // text | offer | system
	Text           string    `bson:"text"`
	AttachmentKeys []string  `bson:"attachmentKeys"`
	CreatedAt      time.Time `bson:"createdAt"`
}

// ---------- notifications, audit, security ----------

type Notification struct {
	ID          string            `bson:"_id"`
	RecipientID string            `bson:"recipientId"`
	Type        string            `bson:"type"`
	Title       string            `bson:"title"`
	Body        string            `bson:"body"`
	Data        map[string]string `bson:"data"`
	ReadAt      *time.Time        `bson:"readAt,omitempty"`
	CreatedAt   time.Time         `bson:"createdAt"`
}

type DeviceToken struct {
	ID        string    `bson:"_id"`
	UserID    string    `bson:"userId"`
	Token     string    `bson:"token"` // unique
	Platform  string    `bson:"platform"`
	UpdatedAt time.Time `bson:"updatedAt"`
}

type AuditLog struct {
	ID         string            `bson:"_id"`
	AdminID    string            `bson:"adminId"`
	AdminEmail string            `bson:"adminEmail"`
	Action     string            `bson:"action"`
	TargetType string            `bson:"targetType"`
	TargetID   string            `bson:"targetId"`
	Details    map[string]string `bson:"details"`
	CreatedAt  time.Time         `bson:"createdAt"`
}

type SecurityEvent struct {
	ID        string    `bson:"_id"`
	UserID    string    `bson:"userId,omitempty"`
	Email     string    `bson:"email,omitempty"`
	Type      string    `bson:"type"` // login_failed | account_locked | login_success | 2fa_failed …
	IP        string    `bson:"ip,omitempty"`
	Details   string    `bson:"details,omitempty"`
	CreatedAt time.Time `bson:"createdAt"`
}
