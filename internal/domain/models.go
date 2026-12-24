// Package domain holds the entities stored in MongoDB (SRS §6, SAD §5.1).
//
// Money is stored in minor units (cents) as int64 in the platform base currency.
// Displayed prices include tax (FR-5.11); no tax is added at checkout.
package domain

import "time"

// ---------- roles, permissions ----------

const (
	RoleCustomer   = "customer"
	RoleFlorist    = "florist"
	RoleAdmin      = "admin"
	RoleSuperAdmin = "super_admin"
)

// Admin permission keys (FR-1.6, US-SA3). Super Admin implicitly has all of them.
const (
	PermUsers         = "users"
	PermShops         = "shops"
	PermOrders        = "orders"
	PermReports       = "reports"
	PermProducts      = "products"
	PermVerifications = "verifications"
	PermAppeals       = "appeals"
	PermCategories    = "categories"
	PermAudit         = "audit"
	PermStats         = "stats"
)

// AllPermissions lists every permission a Super Admin can assign.
var AllPermissions = []string{PermUsers, PermShops, PermOrders, PermReports, PermProducts, PermVerifications, PermAppeals, PermCategories, PermAudit, PermStats}

// ---------- users ----------

const (
	UserActive  = "active"
	UserBlocked = "blocked"
	UserDeleted = "deleted"
)

type Address struct {
	ID        string   `bson:"id" json:"id"`
	Label     string   `bson:"label" json:"label"`
	Line1     string   `bson:"line1" json:"line1"`
	Line2     string   `bson:"line2,omitempty" json:"line2,omitempty"`
	City      string   `bson:"city" json:"city"`
	Region    string   `bson:"region,omitempty" json:"region,omitempty"`
	Postcode  string   `bson:"postcode,omitempty" json:"postcode,omitempty"`
	Country   string   `bson:"country,omitempty" json:"country,omitempty"`
	Lat       *float64 `bson:"lat,omitempty" json:"lat,omitempty"`
	Lng       *float64 `bson:"lng,omitempty" json:"lng,omitempty"`
	IsDefault bool     `bson:"isDefault" json:"isDefault"`
}

type NotificationPrefs struct {
	Orders   bool `bson:"orders" json:"orders"`
	Chat     bool `bson:"chat" json:"chat"`
	Payments bool `bson:"payments" json:"payments"`
	Push     bool `bson:"push" json:"push"`
}

type Preferences struct {
	Language      string            `bson:"language" json:"language"` // en | ru
	Currency      string            `bson:"currency" json:"currency"` // display currency
	Notifications NotificationPrefs `bson:"notifications" json:"notifications"`
	Flowers       []string          `bson:"flowers,omitempty" json:"flowers,omitempty"`
	Occasions     []string          `bson:"occasions,omitempty" json:"occasions,omitempty"`
}

type User struct {
	ID           string      `bson:"_id"`
	Email        string      `bson:"email"`           // lower-cased, unique
	Phone        string      `bson:"phone,omitempty"` // normalized, unique when set
	PasswordHash string      `bson:"passwordHash"`
	FirstName    string      `bson:"firstName"`
	LastName     string      `bson:"lastName"`
	PhotoKey     string      `bson:"photoKey,omitempty"`
	BirthDate    *time.Time  `bson:"birthDate,omitempty"`
	Roles        []string    `bson:"roles"`
	Status       string      `bson:"status"`
	BlockReason  string      `bson:"blockReason,omitempty"`
	ShopID       string      `bson:"shopId,omitempty"`
	Addresses    []Address   `bson:"addresses"`
	Preferences  Preferences `bson:"preferences"`
	// TokenVersion is bumped to revoke every session (block, password reset, deletion).
	TokenVersion int `bson:"tokenVersion"`
	// Login protection (FR-1.8)
	FailedLogins int        `bson:"failedLogins"`
	LockedUntil  *time.Time `bson:"lockedUntil,omitempty"`
	// Admin 2FA (FR-1.7): TOTP secret encrypted at rest.
	TOTPSecretEnc string `bson:"totpSecretEnc,omitempty"`
	TOTPConfirmed bool   `bson:"totpConfirmed"`
	// Recently viewed products for recommendations (FR-2.9), newest last, capped.
	RecentViews []string   `bson:"recentViews,omitempty"`
	CreatedBy   string     `bson:"createdBy,omitempty"`
	CreatedAt   time.Time  `bson:"createdAt"`
	UpdatedAt   time.Time  `bson:"updatedAt"`
	DeletedAt   *time.Time `bson:"deletedAt,omitempty"`
}

func (u *User) HasRole(r string) bool {
	for _, x := range u.Roles {
		if x == r {
			return true
		}
	}
	return false
}

func (u *User) IsAdmin() bool { return u.HasRole(RoleAdmin) || u.HasRole(RoleSuperAdmin) }

type AdminPermissions struct {
	ID          string    `bson:"_id"` // = adminId
	AdminID     string    `bson:"adminId"`
	Permissions []string  `bson:"permissions"`
	AssignedBy  string    `bson:"assignedBy"`
	UpdatedAt   time.Time `bson:"updatedAt"`
}

// Session is one refresh token (stored hashed) for rotation and revocation.
type Session struct {
	ID           string     `bson:"_id"`
	UserID       string     `bson:"userId"`
	TokenHash    string     `bson:"tokenHash"`
	TokenVersion int        `bson:"tokenVersion"`
	UserAgent    string     `bson:"userAgent,omitempty"`
	IP           string     `bson:"ip,omitempty"`
	ExpiresAt    time.Time  `bson:"expiresAt"`
	RevokedAt    *time.Time `bson:"revokedAt,omitempty"`
	CreatedAt    time.Time  `bson:"createdAt"`
}

// PasswordReset is a single-use, time-limited reset token (FR-1.9).
type PasswordReset struct {
	ID        string     `bson:"_id"`
	UserID    string     `bson:"userId"`
	TokenHash string     `bson:"tokenHash"`
	ExpiresAt time.Time  `bson:"expiresAt"`
	UsedAt    *time.Time `bson:"usedAt,omitempty"`
	CreatedAt time.Time  `bson:"createdAt"`
}

// ---------- seller onboarding / shops ----------

const (
	VerificationPending       = "pending"
	VerificationVerified      = "verified"
	VerificationRejected      = "rejected"
	VerificationInfoRequested = "info_requested"
)

type Document struct {
	FileID  string    `bson:"fileId" json:"fileId"`
	Name    string    `bson:"name" json:"name"`
	Type    string    `bson:"type" json:"type"` // business_registration | id_document | lease | other
	AddedAt time.Time `bson:"addedAt" json:"addedAt"`
}

type FloristVerification struct {
	ID         string     `bson:"_id"`
	FloristID  string     `bson:"floristId"`
	ShopID     string     `bson:"shopId"`
	Documents  []Document `bson:"documents"`
	Status     string     `bson:"status"`
	ReviewerID string     `bson:"reviewerId,omitempty"`
	Decision   string     `bson:"decision,omitempty"` // reviewer note
	ReviewedAt *time.Time `bson:"reviewedAt,omitempty"`
	CreatedAt  time.Time  `bson:"createdAt"`
	UpdatedAt  time.Time  `bson:"updatedAt"`
}

const (
	ShopActive    = "active"
	ShopSuspended = "suspended"
	ShopBlocked   = "blocked"
	ShopClosed    = "closed" // owner deleted the account
)

// OpeningHours for one weekday (0=Sunday … 6=Saturday), times "HH:MM" in shop time zone.
type OpeningHours struct {
	Day    int    `bson:"day" json:"day"`
	Open   string `bson:"open" json:"open"`
	Close  string `bson:"close" json:"close"`
	Closed bool   `bson:"closed" json:"closed"`
}

type GeoPoint struct {
	Lat float64 `bson:"lat" json:"lat"`
	Lng float64 `bson:"lng" json:"lng"`
}

type Shop struct {
	ID           string         `bson:"_id"`
	OwnerID      string         `bson:"ownerId"` // unique
	Name         string         `bson:"name"`
	Description  string         `bson:"description"`
	Address      string         `bson:"address"`
	City         string         `bson:"city"`
	Phone        string         `bson:"phone"`
	LogoKey      string         `bson:"logoKey,omitempty"`
	PhotoKeys    []string       `bson:"photoKeys"`
	OpeningHours []OpeningHours `bson:"openingHours"`
	TimeZone     string         `bson:"timeZone"`
	Location     *GeoPoint      `bson:"location,omitempty"`
	Status       string         `bson:"status"`
	StatusReason string         `bson:"statusReason,omitempty"`
	RatingAvg    float64        `bson:"ratingAvg"`
	RatingCount  int            `bson:"ratingCount"`
	CreatedAt    time.Time      `bson:"createdAt"`
	UpdatedAt    time.Time      `bson:"updatedAt"`
}

// ---------- catalog ----------

type Category struct {
	ID          string    `bson:"_id"`
	Name        string    `bson:"name"`
	NameRU      string    `bson:"nameRu,omitempty"`
	Description string    `bson:"description"`
	Active      bool      `bson:"active"`
	CreatedBy   string    `bson:"createdBy"`
	CreatedAt   time.Time `bson:"createdAt"`
	UpdatedAt   time.Time `bson:"updatedAt"`
}

const (
	StockIn  = "in_stock"
	StockOut = "out_of_stock"
)

type Variant struct {
	ID          string `bson:"id" json:"id"`
	Name        string `bson:"name" json:"name"` // S / M / L …
	Size        string `bson:"size" json:"size"` // free text, e.g. "35 cm, 15 stems"
	Price       int64  `bson:"price" json:"price"`
	StockStatus string `bson:"stockStatus" json:"stockStatus"`
}

const (
	ProductPublished = "published"
	ProductHidden    = "hidden"  // hidden by the florist
	ProductDeleted   = "deleted" // removed by the florist; kept for history
)

type Product struct {
	ID              string    `bson:"_id"`
	ShopID          string    `bson:"shopId"`
	OwnerID         string    `bson:"ownerId"` // denormalized shop owner for ownership checks
	Name            string    `bson:"name"`
	Description     string    `bson:"description"`
	CategoryID      string    `bson:"categoryId"`
	ImageKeys       []string  `bson:"imageKeys"` // 1–10, ordered
	FlowerTypes     []string  `bson:"flowerTypes"`
	Colors          []string  `bson:"colors"`
	Composition     string    `bson:"composition"`
	Occasions       []string  `bson:"occasions"`
	PrepTimeMinutes int       `bson:"prepTimeMinutes"`
	DiscountPercent int       `bson:"discountPercent"` // 0–90
	Variants        []Variant `bson:"variants"`
	Status          string    `bson:"status"`
	// Admin moderation (FR-3.8: moderation after publication)
	Moderated        bool   `bson:"moderated"`
	ModerationReason string `bson:"moderationReason,omitempty"`
	// Denormalized for search & listing
	ShopStatus  string    `bson:"shopStatus"`
	ShopName    string    `bson:"shopName"`
	ShopLoc     *GeoPoint `bson:"shopLoc,omitempty"`
	MinPrice    int64     `bson:"minPrice"` // lowest effective (discounted) variant price
	RatingAvg   float64   `bson:"ratingAvg"`
	RatingCount int       `bson:"ratingCount"`
	SoldCount   int       `bson:"soldCount"`
	ViewCount   int       `bson:"viewCount"`
	CreatedAt   time.Time `bson:"createdAt"`
	UpdatedAt   time.Time `bson:"updatedAt"`
}

// EffectivePrice applies the florist discount (FR-3.6), rounding to whole minor units.
func EffectivePrice(price int64, discountPercent int) int64 {
	if discountPercent <= 0 {
		return price
	}
	return (price*int64(100-discountPercent) + 50) / 100
}

// Buyable reports whether new purchases are allowed for the product.
func (p *Product) Buyable() bool {
	return p.Status == ProductPublished && !p.Moderated && p.ShopStatus == ShopActive
}

func (p *Product) Variant(id string) *Variant {
	for i := range p.Variants {
		if p.Variants[i].ID == id {
			return &p.Variants[i]
		}
	}
	return nil
}

// ---------- cart & favorites ----------

type CartItem struct {
	ID        string    `bson:"id" json:"id"`
	ProductID string    `bson:"productId" json:"productId"`
	VariantID string    `bson:"variantId" json:"variantId"`
	ShopID    string    `bson:"shopId" json:"shopId"`
	Quantity  int       `bson:"quantity" json:"quantity"`
	AddedAt   time.Time `bson:"addedAt" json:"addedAt"`
}

type Cart struct {
	ID         string     `bson:"_id"`
	CustomerID string     `bson:"customerId"` // unique: one active cart
	Items      []CartItem `bson:"items"`
	UpdatedAt  time.Time  `bson:"updatedAt"`
}

type Favorites struct {
	ID         string    `bson:"_id"`
	CustomerID string    `bson:"customerId"` // unique
	ProductIDs []string  `bson:"productIds"`
	UpdatedAt  time.Time `bson:"updatedAt"`
}

// ---------- files (object storage metadata) ----------

const (
	FileProductImage = "product_image"
	FileShopImage    = "shop_image"
	FileAvatar       = "avatar"
	FileDocument     = "verification_document"
	FileChat         = "chat_attachment"
	FileReference    = "reference_photo"
)

type File struct {
	ID        string    `bson:"_id"`
	OwnerID   string    `bson:"ownerId"`
	Kind      string    `bson:"kind"`
	Key       string    `bson:"key"`
	Mime      string    `bson:"mime"`
	Size      int64     `bson:"size"`
	Name      string    `bson:"name"`
	Public    bool      `bson:"public"`
	CreatedAt time.Time `bson:"createdAt"`
}

// Lat2Geo returns the address position, or nil when it has no coordinates.
func (a Address) Lat2Geo() *GeoPoint {
	if a.Lat == nil || a.Lng == nil {
		return nil
	}
	return &GeoPoint{Lat: *a.Lat, Lng: *a.Lng}
}
