// Package repository is the data-access layer (SAD §4.1): typed access to each MongoDB
// collection, index definitions and query helpers. Business rules live in package service.
package repository

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Abdu1az1z01/flower_market_backend/internal/datastore"
	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
)

// Collection names (SRS §6 / SAD §5.1, plus sessions, passwordResets, files,
// deviceTokens and securityEvents needed by the security and storage design).
const (
	CUsers                = "users"
	CAdminPermissions     = "adminPermissions"
	CSessions             = "sessions"
	CPasswordResets       = "passwordResets"
	CFloristVerifications = "floristVerifications"
	CShops                = "shops"
	CCategories           = "categories"
	CProducts             = "products"
	CCarts                = "carts"
	CFavorites            = "favorites"
	COrders               = "orders"
	CSuborders            = "suborders"
	CDeliveries           = "deliveries"
	CPayments             = "payments"
	CSellerPayouts        = "sellerPayouts"
	CReviews              = "reviews"
	CReports              = "reports"
	CAppeals              = "appeals"
	CCustomRequests       = "customBouquetRequests"
	CCustomOrders         = "customBouquetOrders"
	CConversations        = "conversations"
	CMessages             = "messages"
	CNotifications        = "notifications"
	CDeviceTokens         = "deviceTokens"
	CAuditLogs            = "auditLogs"
	CSecurityEvents       = "securityEvents"
	CFiles                = "files"
)

func asc(f string) datastore.SortField  { return datastore.SortField{Field: f} }
func desc(f string) datastore.SortField { return datastore.SortField{Field: f, Desc: true} }

// Indexes (SAD §5.2, NFR-1.3).
var Indexes = []datastore.Index{
	{Collection: CUsers, Keys: []datastore.SortField{asc("email")}, Unique: true},
	{Collection: CUsers, Keys: []datastore.SortField{asc("phone")}, Unique: true, Sparse: true},
	{Collection: CUsers, Keys: []datastore.SortField{asc("roles"), asc("status")}},
	{Collection: CAdminPermissions, Keys: []datastore.SortField{asc("adminId")}, Unique: true},
	{Collection: CSessions, Keys: []datastore.SortField{asc("tokenHash")}, Unique: true},
	{Collection: CSessions, Keys: []datastore.SortField{asc("userId")}},
	{Collection: CPasswordResets, Keys: []datastore.SortField{asc("tokenHash")}, Unique: true},
	{Collection: CFloristVerifications, Keys: []datastore.SortField{asc("shopId")}, Unique: true},
	{Collection: CFloristVerifications, Keys: []datastore.SortField{asc("status"), desc("createdAt")}},
	{Collection: CShops, Keys: []datastore.SortField{asc("ownerId")}, Unique: true},
	{Collection: CShops, Keys: []datastore.SortField{asc("status")}},
	{Collection: CCategories, Keys: []datastore.SortField{asc("name")}, Unique: true},
	{Collection: CProducts, Keys: []datastore.SortField{asc("shopId"), asc("status")}},
	{Collection: CProducts, Keys: []datastore.SortField{asc("status"), asc("shopStatus"), desc("soldCount")}},
	{Collection: CProducts, Keys: []datastore.SortField{asc("categoryId")}},
	{Collection: CCarts, Keys: []datastore.SortField{asc("customerId")}, Unique: true},
	{Collection: CFavorites, Keys: []datastore.SortField{asc("customerId")}, Unique: true},
	{Collection: COrders, Keys: []datastore.SortField{asc("customerId"), desc("createdAt")}},
	{Collection: COrders, Keys: []datastore.SortField{asc("customerId"), asc("idempotencyKey")}, Unique: true, Sparse: true},
	{Collection: COrders, Keys: []datastore.SortField{asc("status"), desc("createdAt")}},
	{Collection: CSuborders, Keys: []datastore.SortField{asc("masterOrderId")}},
	{Collection: CSuborders, Keys: []datastore.SortField{asc("shopId"), asc("status"), desc("createdAt")}},
	{Collection: CDeliveries, Keys: []datastore.SortField{asc("masterOrderId")}, Unique: true},
	{Collection: CDeliveries, Keys: []datastore.SortField{asc("providerRef")}},
	{Collection: CPayments, Keys: []datastore.SortField{asc("orderId")}},
	{Collection: CPayments, Keys: []datastore.SortField{asc("providerRef")}},
	{Collection: CSellerPayouts, Keys: []datastore.SortField{asc("suborderId")}, Unique: true, Sparse: true},
	{Collection: CSellerPayouts, Keys: []datastore.SortField{asc("shopId"), desc("createdAt")}},
	{Collection: CReviews, Keys: []datastore.SortField{asc("customerId"), asc("productId"), asc("suborderId")}, Unique: true},
	{Collection: CReviews, Keys: []datastore.SortField{asc("productId"), desc("createdAt")}},
	{Collection: CReviews, Keys: []datastore.SortField{asc("shopId"), desc("createdAt")}},
	{Collection: CReports, Keys: []datastore.SortField{asc("status"), desc("createdAt")}},
	{Collection: CAppeals, Keys: []datastore.SortField{asc("status"), desc("createdAt")}},
	{Collection: CCustomRequests, Keys: []datastore.SortField{asc("shopId"), asc("status")}},
	{Collection: CCustomRequests, Keys: []datastore.SortField{asc("customerId"), desc("createdAt")}},
	{Collection: CCustomOrders, Keys: []datastore.SortField{asc("requestId")}, Unique: true},
	{Collection: CConversations, Keys: []datastore.SortField{asc("contextType"), asc("contextId")}, Unique: true},
	{Collection: CConversations, Keys: []datastore.SortField{asc("customerId")}},
	{Collection: CConversations, Keys: []datastore.SortField{asc("floristId")}},
	{Collection: CMessages, Keys: []datastore.SortField{asc("conversationId"), asc("createdAt")}},
	{Collection: CNotifications, Keys: []datastore.SortField{asc("recipientId"), desc("createdAt")}},
	{Collection: CDeviceTokens, Keys: []datastore.SortField{asc("token")}, Unique: true},
	{Collection: CAuditLogs, Keys: []datastore.SortField{desc("createdAt")}},
	{Collection: CSecurityEvents, Keys: []datastore.SortField{desc("createdAt")}},
}

// Repo is a typed repository over one collection.
type Repo[T any] struct {
	C datastore.Collection
}

func mapErr(err error) error {
	if errors.Is(err, datastore.ErrNotFound) {
		return domain.ErrNotFound
	}
	return err
}

// IsDuplicate reports a unique-index violation.
func IsDuplicate(err error) bool { return errors.Is(err, datastore.ErrDuplicate) }

func (r Repo[T]) Insert(ctx context.Context, v *T) error { return r.C.Insert(ctx, v) }

func (r Repo[T]) Get(ctx context.Context, id string) (*T, error) {
	return r.FindOne(ctx, bson.M{"_id": id})
}

func (r Repo[T]) FindOne(ctx context.Context, filter bson.M) (*T, error) {
	var v T
	if err := r.C.FindOne(ctx, filter, &v); err != nil {
		return nil, mapErr(err)
	}
	return &v, nil
}

func (r Repo[T]) List(ctx context.Context, filter bson.M, opts datastore.FindOpts) ([]T, error) {
	var out []T
	if err := r.C.Find(ctx, filter, opts, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []T{}
	}
	return out, nil
}

// Page returns one page and the total count (NFR-1.3).
func (r Repo[T]) Page(ctx context.Context, filter bson.M, sort []datastore.SortField, p Paging) ([]T, int64, error) {
	total, err := r.C.Count(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	items, err := r.List(ctx, filter, datastore.FindOpts{Sort: sort, Skip: int64((p.Page - 1) * p.Size), Limit: int64(p.Size)})
	return items, total, err
}

func (r Repo[T]) Count(ctx context.Context, filter bson.M) (int64, error) {
	return r.C.Count(ctx, filter)
}

// Update applies an update to one document by id; ErrNotFound if it doesn't exist.
func (r Repo[T]) Update(ctx context.Context, id string, update bson.M) error {
	n, err := r.C.UpdateOne(ctx, bson.M{"_id": id}, update)
	if err != nil {
		return err
	}
	if n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// UpdateWhere applies an update to the first document matching filter (optimistic guards).
func (r Repo[T]) UpdateWhere(ctx context.Context, filter, update bson.M) (int64, error) {
	return r.C.UpdateOne(ctx, filter, update)
}

func (r Repo[T]) UpdateMany(ctx context.Context, filter, update bson.M) (int64, error) {
	return r.C.UpdateMany(ctx, filter, update)
}

func (r Repo[T]) Upsert(ctx context.Context, filter, update bson.M) error {
	_, err := r.C.UpdateOne(ctx, filter, update, datastore.UpdateOpts{Upsert: true})
	return err
}

func (r Repo[T]) Delete(ctx context.Context, filter bson.M) (int64, error) {
	return r.C.DeleteMany(ctx, filter)
}

// Paging is 1-based page/size with sane bounds.
type Paging struct {
	Page int
	Size int
}

func NewPaging(page, size int) Paging {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20
	}
	if size > 100 {
		size = 100
	}
	return Paging{Page: page, Size: size}
}

// Repos bundles every repository.
type Repos struct {
	Store          datastore.Store
	Users          Repo[domain.User]
	AdminPerms     Repo[domain.AdminPermissions]
	Sessions       Repo[domain.Session]
	PasswordResets Repo[domain.PasswordReset]
	Verifications  Repo[domain.FloristVerification]
	Shops          Repo[domain.Shop]
	Categories     Repo[domain.Category]
	Products       Repo[domain.Product]
	Carts          Repo[domain.Cart]
	Favorites      Repo[domain.Favorites]
	Orders         Repo[domain.Order]
	Suborders      Repo[domain.Suborder]
	Deliveries     Repo[domain.Delivery]
	Payments       Repo[domain.Payment]
	Payouts        Repo[domain.SellerPayout]
	Reviews        Repo[domain.Review]
	Reports        Repo[domain.Report]
	Appeals        Repo[domain.Appeal]
	CustomRequests Repo[domain.CustomBouquetRequest]
	CustomOrders   Repo[domain.CustomBouquetOrder]
	Conversations  Repo[domain.Conversation]
	Messages       Repo[domain.Message]
	Notifications  Repo[domain.Notification]
	DeviceTokens   Repo[domain.DeviceToken]
	Audit          Repo[domain.AuditLog]
	Security       Repo[domain.SecurityEvent]
	Files          Repo[domain.File]
}

func New(s datastore.Store) *Repos {
	return &Repos{
		Store:          s,
		Users:          Repo[domain.User]{s.C(CUsers)},
		AdminPerms:     Repo[domain.AdminPermissions]{s.C(CAdminPermissions)},
		Sessions:       Repo[domain.Session]{s.C(CSessions)},
		PasswordResets: Repo[domain.PasswordReset]{s.C(CPasswordResets)},
		Verifications:  Repo[domain.FloristVerification]{s.C(CFloristVerifications)},
		Shops:          Repo[domain.Shop]{s.C(CShops)},
		Categories:     Repo[domain.Category]{s.C(CCategories)},
		Products:       Repo[domain.Product]{s.C(CProducts)},
		Carts:          Repo[domain.Cart]{s.C(CCarts)},
		Favorites:      Repo[domain.Favorites]{s.C(CFavorites)},
		Orders:         Repo[domain.Order]{s.C(COrders)},
		Suborders:      Repo[domain.Suborder]{s.C(CSuborders)},
		Deliveries:     Repo[domain.Delivery]{s.C(CDeliveries)},
		Payments:       Repo[domain.Payment]{s.C(CPayments)},
		Payouts:        Repo[domain.SellerPayout]{s.C(CSellerPayouts)},
		Reviews:        Repo[domain.Review]{s.C(CReviews)},
		Reports:        Repo[domain.Report]{s.C(CReports)},
		Appeals:        Repo[domain.Appeal]{s.C(CAppeals)},
		CustomRequests: Repo[domain.CustomBouquetRequest]{s.C(CCustomRequests)},
		CustomOrders:   Repo[domain.CustomBouquetOrder]{s.C(CCustomOrders)},
		Conversations:  Repo[domain.Conversation]{s.C(CConversations)},
		Messages:       Repo[domain.Message]{s.C(CMessages)},
		Notifications:  Repo[domain.Notification]{s.C(CNotifications)},
		DeviceTokens:   Repo[domain.DeviceToken]{s.C(CDeviceTokens)},
		Audit:          Repo[domain.AuditLog]{s.C(CAuditLogs)},
		Security:       Repo[domain.SecurityEvent]{s.C(CSecurityEvents)},
		Files:          Repo[domain.File]{s.C(CFiles)},
	}
}

// ---------- named queries used by several modules ----------

func (r *Repos) UserByEmail(ctx context.Context, email string) (*domain.User, error) {
	return r.Users.FindOne(ctx, bson.M{"email": strings.ToLower(strings.TrimSpace(email))})
}

func (r *Repos) ShopByOwner(ctx context.Context, ownerID string) (*domain.Shop, error) {
	return r.Shops.FindOne(ctx, bson.M{"ownerId": ownerID})
}

func (r *Repos) SubordersOf(ctx context.Context, orderID string) ([]domain.Suborder, error) {
	return r.Suborders.List(ctx, bson.M{"masterOrderId": orderID}, datastore.FindOpts{Sort: []datastore.SortField{asc("createdAt"), asc("_id")}})
}

func (r *Repos) DeliveryOf(ctx context.Context, orderID string) (*domain.Delivery, error) {
	return r.Deliveries.FindOne(ctx, bson.M{"masterOrderId": orderID})
}

// AdminsWithPermission returns active admin ids allowed to handle a topic (plus every Super Admin).
func (r *Repos) AdminsWithPermission(ctx context.Context, perm string) ([]string, error) {
	supers, err := r.Users.List(ctx, bson.M{"roles": domain.RoleSuperAdmin, "status": domain.UserActive}, datastore.FindOpts{})
	if err != nil {
		return nil, err
	}
	ids := map[string]bool{}
	for _, u := range supers {
		ids[u.ID] = true
	}
	perms, err := r.AdminPerms.List(ctx, bson.M{"permissions": perm}, datastore.FindOpts{})
	if err != nil {
		return nil, err
	}
	for _, p := range perms {
		u, err := r.Users.Get(ctx, p.AdminID)
		if err == nil && u.Status == domain.UserActive {
			ids[p.AdminID] = true
		}
	}
	out := make([]string, 0, len(ids))
	for id := range ids {
		out = append(out, id)
	}
	return out, nil
}

// NewID returns a new document id (ObjectID hex).
func NewID() string { return bson.NewObjectID().Hex() }

// Now is UTC truncated to milliseconds (MongoDB date precision).
func Now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
