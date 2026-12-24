package service

import (
	"context"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Abdu1az1z01/flower_market_backend/internal/datastore"
	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/repository"
	"github.com/Abdu1az1z01/flower_market_backend/internal/security"
)

// ---------- Administration & permissions (FR-1.4–1.6, FR-9.3, US-A*, US-SA*) ----------
// Every action checks the admin's current permissions and is written to the audit log.

// ---- users (US-A2, US-A3) ----

type AdminUserView struct {
	UserView
	BlockReason string     `json:"blockReason,omitempty"`
	ShopName    string     `json:"shopName,omitempty"`
	OrderCount  int64      `json:"orderCount"`
	LockedUntil *time.Time `json:"lockedUntil,omitempty"`
}

type AdminUserFilter struct {
	Q      string `json:"q"`
	Role   string `json:"role"`
	Status string `json:"status"`
	Page   int    `json:"page"`
	Size   int    `json:"pageSize"`
}

func (s *Service) AdminUsers(ctx context.Context, a *Actor, f AdminUserFilter) (*Page[AdminUserView], error) {
	if err := requirePerm(a, domain.PermUsers); err != nil {
		return nil, err
	}
	q := bson.M{"roles": bson.M{"$nin": bson.A{domain.RoleAdmin, domain.RoleSuperAdmin}}, "status": bson.M{"$ne": domain.UserDeleted}}
	if f.Role == domain.RoleCustomer || f.Role == domain.RoleFlorist {
		q["roles"] = bson.M{"$all": bson.A{f.Role}, "$nin": bson.A{domain.RoleAdmin, domain.RoleSuperAdmin}}
	}
	if f.Status == domain.UserActive || f.Status == domain.UserBlocked {
		q["status"] = f.Status
	}
	if f.Q != "" {
		re := bson.M{"$regex": regexEscape(f.Q), "$options": "i"}
		q["$or"] = bson.A{bson.M{"email": re}, bson.M{"firstName": re}, bson.M{"lastName": re}, bson.M{"phone": re}}
	}
	pg := repository.NewPaging(f.Page, f.Size)
	items, total, err := s.r.Users.Page(ctx, q, []datastore.SortField{desc("createdAt"), asc("_id")}, pg)
	if err != nil {
		return nil, err
	}
	out := &Page[AdminUserView]{Total: total, Page: pg.Page, PageSize: pg.Size, Items: []AdminUserView{}}
	for i := range items {
		out.Items = append(out.Items, s.adminUserView(ctx, &items[i]))
	}
	return out, nil
}

func (s *Service) adminUserView(ctx context.Context, u *domain.User) AdminUserView {
	v := AdminUserView{UserView: s.userView(u), BlockReason: u.BlockReason, LockedUntil: u.LockedUntil}
	if u.ShopID != "" {
		if sh, err := s.r.Shops.Get(ctx, u.ShopID); err == nil {
			v.ShopName = sh.Name
		}
	}
	v.OrderCount, _ = s.r.Orders.Count(ctx, bson.M{"customerId": u.ID})
	return v
}

func (s *Service) AdminUser(ctx context.Context, a *Actor, id string) (*AdminUserView, error) {
	if err := requirePerm(a, domain.PermUsers); err != nil {
		return nil, err
	}
	u, err := s.r.Users.Get(ctx, id)
	if err != nil || u.IsAdmin() {
		return nil, domain.ErrNotFound
	}
	v := s.adminUserView(ctx, u)
	return &v, nil
}

// BlockUser revokes all sessions and blocks protected actions (FR-1.10).
func (s *Service) BlockUser(ctx context.Context, a *Actor, id, reason string) (*AdminUserView, error) {
	if err := requirePerm(a, domain.PermUsers); err != nil {
		return nil, err
	}
	reason = clean(reason, 500)
	if reason == "" {
		return nil, domain.Validation(map[string]string{"reason": "required"})
	}
	u, err := s.r.Users.Get(ctx, id)
	if err != nil || u.IsAdmin() || u.Status == domain.UserDeleted {
		return nil, domain.ErrNotFound
	}
	if err := s.r.Users.Update(ctx, id, bson.M{"$set": bson.M{"status": domain.UserBlocked, "blockReason": reason, "updatedAt": s.now()}}); err != nil {
		return nil, err
	}
	if err := s.revokeAll(ctx, id); err != nil {
		return nil, err
	}
	s.audit(ctx, a, "user.block", domain.TargetUser, id, map[string]string{"reason": reason})
	return s.AdminUser(ctx, a, id)
}

// UnblockUser: old sessions stay revoked; the user signs in again (US-A3 #2).
func (s *Service) UnblockUser(ctx context.Context, a *Actor, id, note string) (*AdminUserView, error) {
	if err := requirePerm(a, domain.PermUsers); err != nil {
		return nil, err
	}
	u, err := s.r.Users.Get(ctx, id)
	if err != nil || u.IsAdmin() || u.Status != domain.UserBlocked {
		return nil, domain.ErrNotFound
	}
	if err := s.r.Users.Update(ctx, id, bson.M{"$set": bson.M{"status": domain.UserActive, "updatedAt": s.now()}, "$unset": bson.M{"blockReason": ""}}); err != nil {
		return nil, err
	}
	s.audit(ctx, a, "user.unblock", domain.TargetUser, id, map[string]string{"note": clean(note, 300)})
	return s.AdminUser(ctx, a, id)
}

// ---- shops (US-A4) ----

type AdminShopFilter struct {
	Q            string `json:"q"`
	Status       string `json:"status"`
	Verification string `json:"verification"`
	Page         int    `json:"page"`
	Size         int    `json:"pageSize"`
}

type AdminShopView struct {
	ShopView
	OwnerName          string `json:"ownerName"`
	OwnerEmail         string `json:"ownerEmail"`
	VerificationID     string `json:"verificationId,omitempty"`
	VerificationStatus string `json:"verificationStatus,omitempty"`
	ProductCount       int64  `json:"productCount"`
	SuborderCount      int64  `json:"suborderCount"`
}

func (s *Service) adminShopView(ctx context.Context, sh *domain.Shop) AdminShopView {
	v := AdminShopView{ShopView: s.shopView(sh, nil)}
	v.StatusReason = sh.StatusReason
	if u, err := s.r.Users.Get(ctx, sh.OwnerID); err == nil {
		v.OwnerName, v.OwnerEmail = fullName(u), u.Email
	}
	if ver, err := s.r.Verifications.FindOne(ctx, bson.M{"shopId": sh.ID}); err == nil {
		v.VerificationID, v.VerificationStatus = ver.ID, ver.Status
	}
	v.ProductCount, _ = s.r.Products.Count(ctx, bson.M{"shopId": sh.ID, "status": bson.M{"$ne": domain.ProductDeleted}})
	v.SuborderCount, _ = s.r.Suborders.Count(ctx, bson.M{"shopId": sh.ID, "visibleToSeller": true})
	return v
}

func (s *Service) AdminShops(ctx context.Context, a *Actor, f AdminShopFilter) (*Page[AdminShopView], error) {
	if !a.Can(domain.PermShops) && !a.Can(domain.PermVerifications) {
		return nil, domain.ErrForbidden
	}
	q := bson.M{}
	if f.Status != "" {
		q["status"] = f.Status
	}
	if f.Q != "" {
		q["name"] = bson.M{"$regex": regexEscape(f.Q), "$options": "i"}
	}
	if f.Verification != "" {
		vers, _ := s.r.Verifications.List(ctx, bson.M{"status": f.Verification}, dsNone)
		ids := bson.A{}
		for _, v := range vers {
			ids = append(ids, v.ShopID)
		}
		q["_id"] = bson.M{"$in": ids}
	}
	pg := repository.NewPaging(f.Page, f.Size)
	items, total, err := s.r.Shops.Page(ctx, q, []datastore.SortField{desc("createdAt"), asc("_id")}, pg)
	if err != nil {
		return nil, err
	}
	out := &Page[AdminShopView]{Total: total, Page: pg.Page, PageSize: pg.Size, Items: []AdminShopView{}}
	for i := range items {
		out.Items = append(out.Items, s.adminShopView(ctx, &items[i]))
	}
	return out, nil
}

// SetShopStatus suspends, blocks or restores a shop. Its products become unavailable for
// new purchases immediately (US-A4 #1).
func (s *Service) SetShopStatus(ctx context.Context, a *Actor, id, status, reason string) (*AdminShopView, error) {
	if err := requirePerm(a, domain.PermShops); err != nil {
		return nil, err
	}
	if status != domain.ShopActive && status != domain.ShopSuspended && status != domain.ShopBlocked {
		return nil, domain.Validation(map[string]string{"status": "invalid"})
	}
	reason = clean(reason, 500)
	if status != domain.ShopActive && reason == "" {
		return nil, domain.Validation(map[string]string{"reason": "required"})
	}
	sh, err := s.r.Shops.Get(ctx, id)
	if err != nil || sh.Status == domain.ShopClosed {
		return nil, domain.ErrNotFound
	}
	set := bson.M{"status": status, "statusReason": reason, "updatedAt": s.now()}
	if status == domain.ShopActive {
		set["statusReason"] = ""
	}
	if err := s.r.Shops.Update(ctx, id, bson.M{"$set": set}); err != nil {
		return nil, err
	}
	sh.Status = status
	s.syncShopToProducts(ctx, sh)
	s.audit(ctx, a, "shop.status", domain.TargetShop, id, map[string]string{"status": status, "reason": reason})
	msg := "Your shop is active again."
	if status != domain.ShopActive {
		msg = "Your shop was " + status + ": " + reason + ". You can submit an appeal."
	}
	s.notify(ctx, sh.OwnerID, NShopStatus, "Shop status changed", msg, map[string]string{"shopId": id, "status": status})
	v := s.adminShopView(ctx, sh)
	return &v, nil
}

// ---- verifications (US-A7) ----

type AdminVerificationView struct {
	VerificationView
	ShopName   string `json:"shopName"`
	OwnerName  string `json:"ownerName"`
	OwnerEmail string `json:"ownerEmail"`
	ShopStatus string `json:"shopStatus"`
}

func (s *Service) adminVerificationView(ctx context.Context, v *domain.FloristVerification) AdminVerificationView {
	out := AdminVerificationView{VerificationView: s.verificationView(ctx, v)}
	if sh, err := s.r.Shops.Get(ctx, v.ShopID); err == nil {
		out.ShopName, out.ShopStatus = sh.Name, sh.Status
	}
	if u, err := s.r.Users.Get(ctx, v.FloristID); err == nil {
		out.OwnerName, out.OwnerEmail = fullName(u), u.Email
	}
	return out
}

func (s *Service) AdminVerifications(ctx context.Context, a *Actor, status string, page, size int) (*Page[AdminVerificationView], error) {
	if err := requirePerm(a, domain.PermVerifications); err != nil {
		return nil, err
	}
	q := bson.M{}
	if status != "" {
		q["status"] = status
	}
	pg := repository.NewPaging(page, size)
	items, total, err := s.r.Verifications.Page(ctx, q, []datastore.SortField{desc("createdAt"), asc("_id")}, pg)
	if err != nil {
		return nil, err
	}
	out := &Page[AdminVerificationView]{Total: total, Page: pg.Page, PageSize: pg.Size, Items: []AdminVerificationView{}}
	for i := range items {
		out.Items = append(out.Items, s.adminVerificationView(ctx, &items[i]))
	}
	return out, nil
}

func (s *Service) AdminVerification(ctx context.Context, a *Actor, id string) (*AdminVerificationView, error) {
	if err := requirePerm(a, domain.PermVerifications); err != nil {
		return nil, err
	}
	v, err := s.r.Verifications.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	s.audit(ctx, a, "verification.view_documents", "verification", id, nil) // document access is audited
	out := s.adminVerificationView(ctx, v)
	return &out, nil
}

// DecideVerification records the review. It never stops the shop by itself (US-S8 #2);
// restricting a shop is a separate, explicit action.
func (s *Service) DecideVerification(ctx context.Context, a *Actor, id, status, note string) (*AdminVerificationView, error) {
	if err := requirePerm(a, domain.PermVerifications); err != nil {
		return nil, err
	}
	if status != domain.VerificationVerified && status != domain.VerificationRejected && status != domain.VerificationInfoRequested {
		return nil, domain.Validation(map[string]string{"status": "invalid"})
	}
	note = clean(note, 1000)
	if status != domain.VerificationVerified && note == "" {
		return nil, domain.Validation(map[string]string{"note": "required"})
	}
	v, err := s.r.Verifications.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	now := s.now()
	if err := s.r.Verifications.Update(ctx, id, bson.M{"$set": bson.M{"status": status, "decision": note, "reviewerId": a.UserID, "reviewedAt": now, "updatedAt": now}}); err != nil {
		return nil, err
	}
	s.audit(ctx, a, "verification.decision", "verification", id, map[string]string{"status": status, "note": note})
	s.notify(ctx, v.FloristID, NVerificationDecision, "Verification update", "Your documents: "+strings.ReplaceAll(status, "_", " ")+". "+note, map[string]string{"verificationId": id, "status": status})
	return s.AdminVerification(ctx, a, id)
}

// ---- products (US-A5) ----

func (s *Service) AdminProducts(ctx context.Context, a *Actor, q string, moderated *bool, shopID string, page, size int) (*Page[ProductView], error) {
	if err := requirePerm(a, domain.PermProducts); err != nil {
		return nil, err
	}
	f := bson.M{"status": bson.M{"$ne": domain.ProductDeleted}}
	if q != "" {
		f["name"] = bson.M{"$regex": regexEscape(q), "$options": "i"}
	}
	if moderated != nil {
		f["moderated"] = *moderated
	}
	if shopID != "" {
		f["shopId"] = shopID
	}
	pg := repository.NewPaging(page, size)
	items, total, err := s.r.Products.Page(ctx, f, []datastore.SortField{desc("createdAt"), asc("_id")}, pg)
	if err != nil {
		return nil, err
	}
	out := &Page[ProductView]{Total: total, Page: pg.Page, PageSize: pg.Size, Items: []ProductView{}}
	for i := range items {
		v := s.productView(&items[i], nil)
		v.ModerationReason = items[i].ModerationReason
		out.Items = append(out.Items, v)
	}
	return out, nil
}

// ModerateProduct hides or restores a product after publication (FR-3.8).
func (s *Service) ModerateProduct(ctx context.Context, a *Actor, id, action, reason string) (*ProductView, error) {
	if err := requirePerm(a, domain.PermProducts); err != nil {
		return nil, err
	}
	p, err := s.r.Products.Get(ctx, id)
	if err != nil || p.Status == domain.ProductDeleted {
		return nil, domain.ErrNotFound
	}
	reason = clean(reason, 500)
	set := bson.M{"updatedAt": s.now()}
	switch action {
	case "hide":
		if reason == "" {
			return nil, domain.Validation(map[string]string{"reason": "required"})
		}
		set["moderated"], set["moderationReason"] = true, reason
	case "restore":
		set["moderated"], set["moderationReason"] = false, ""
	default:
		return nil, domain.Validation(map[string]string{"action": "invalid"})
	}
	if err := s.r.Products.Update(ctx, id, bson.M{"$set": set}); err != nil {
		return nil, err
	}
	s.audit(ctx, a, "product."+action, domain.TargetProduct, id, map[string]string{"reason": reason})
	s.notify(ctx, p.OwnerID, NProductModerated, "Product moderation", p.Name+": "+action+". "+reason, map[string]string{"productId": id, "action": action})
	p, _ = s.r.Products.Get(ctx, id)
	v := s.productView(p, nil)
	v.ModerationReason = p.ModerationReason
	return &v, nil
}

// ---- orders (US-A8) — no chat content is exposed ----

type AdminOrderFilter struct {
	Q      string `json:"q"`
	Status string `json:"status"`
	ShopID string `json:"shopId"`
	Method string `json:"method"`
	Page   int    `json:"page"`
	Size   int    `json:"pageSize"`
}

type AdminOrderView struct {
	OrderView
	CustomerName  string `json:"customerName"`
	CustomerEmail string `json:"customerEmail"`
}

func (s *Service) AdminOrders(ctx context.Context, a *Actor, f AdminOrderFilter) (*Page[AdminOrderView], error) {
	if err := requirePerm(a, domain.PermOrders); err != nil {
		return nil, err
	}
	q := bson.M{}
	if f.Status != "" {
		q["status"] = f.Status
	}
	if f.ShopID != "" {
		q["shopIds"] = f.ShopID
	}
	if f.Method != "" {
		q["method"] = f.Method
	}
	if f.Q != "" {
		q["number"] = bson.M{"$regex": regexEscape(f.Q), "$options": "i"}
	}
	pg := repository.NewPaging(f.Page, f.Size)
	items, total, err := s.r.Orders.Page(ctx, q, []datastore.SortField{desc("createdAt"), asc("_id")}, pg)
	if err != nil {
		return nil, err
	}
	out := &Page[AdminOrderView]{Total: total, Page: pg.Page, PageSize: pg.Size, Items: []AdminOrderView{}}
	for i := range items {
		v, err := s.adminOrderView(ctx, &items[i], true)
		if err != nil {
			return nil, err
		}
		out.Items = append(out.Items, *v)
	}
	return out, nil
}

func (s *Service) adminOrderView(ctx context.Context, o *domain.Order, list bool) (*AdminOrderView, error) {
	ov, err := s.orderView(ctx, nil, o, list)
	if err != nil {
		return nil, err
	}
	v := &AdminOrderView{OrderView: *ov}
	if u, err := s.r.Users.Get(ctx, o.CustomerID); err == nil {
		v.CustomerName, v.CustomerEmail = fullName(u), u.Email
	}
	if v.Payment != nil {
		v.Payment.CheckoutURL = ""
	}
	for i := range v.Suborders {
		v.Suborders[i].ConversationID = "" // chats are private (FR-8.6)
	}
	return v, nil
}

func (s *Service) AdminOrder(ctx context.Context, a *Actor, id string) (*AdminOrderView, error) {
	if err := requirePerm(a, domain.PermOrders); err != nil {
		return nil, err
	}
	o, err := s.r.Orders.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.adminOrderView(ctx, o, false)
}

// AdminCancelOrder is an administrative intervention (e.g. fraud), audited.
func (s *Service) AdminCancelOrder(ctx context.Context, a *Actor, id, reason string) (*AdminOrderView, error) {
	if err := requirePerm(a, domain.PermOrders); err != nil {
		return nil, err
	}
	reason = clean(reason, 500)
	if reason == "" {
		return nil, domain.Validation(map[string]string{"reason": "required"})
	}
	o, err := s.r.Orders.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if o.Status == domain.OrderCancelled || o.Status == domain.OrderDelivered {
		return nil, domain.ErrCannotCancel
	}
	if _, err := s.cancelOrder(ctx, o, "admin:"+a.UserID, reason); err != nil {
		return nil, err
	}
	s.audit(ctx, a, "order.cancel", "order", id, map[string]string{"reason": reason})
	return s.AdminOrder(ctx, a, id)
}

// ---- reports (US-A6) ----

func (s *Service) AdminReports(ctx context.Context, a *Actor, status, targetType string, page, size int) (*Page[ReportView], error) {
	if err := requirePerm(a, domain.PermReports); err != nil {
		return nil, err
	}
	q := bson.M{}
	if status != "" {
		q["status"] = status
	}
	if targetType != "" {
		q["targetType"] = targetType
	}
	pg := repository.NewPaging(page, size)
	items, total, err := s.r.Reports.Page(ctx, q, []datastore.SortField{desc("createdAt"), asc("_id")}, pg)
	if err != nil {
		return nil, err
	}
	out := &Page[ReportView]{Total: total, Page: pg.Page, PageSize: pg.Size, Items: []ReportView{}}
	for i := range items {
		out.Items = append(out.Items, s.reportView(ctx, &items[i]))
	}
	return out, nil
}

type ResolveReportInput struct {
	Decision string `json:"decision"` // resolved | dismissed
	Note     string `json:"note"`
	// Optional sanction within the admin's own permissions:
	// hide_product (products), remove_review (reports), suspend_shop (shops), block_user (users)
	Action string `json:"action"`
}

func (s *Service) ResolveReport(ctx context.Context, a *Actor, id string, in ResolveReportInput) (*ReportView, error) {
	if err := requirePerm(a, domain.PermReports); err != nil {
		return nil, err
	}
	r, err := s.r.Reports.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if r.Status != domain.ReportOpen {
		return nil, domain.ErrConflict
	}
	if in.Decision != domain.ReportResolved && in.Decision != domain.ReportDismissed {
		return nil, domain.Validation(map[string]string{"decision": "invalid"})
	}
	note := clean(in.Note, 1000)
	if note == "" {
		note = in.Decision
	}
	switch in.Action {
	case "":
	case "hide_product":
		if r.TargetType != domain.TargetProduct {
			return nil, domain.Validation(map[string]string{"action": "not_applicable"})
		}
		if _, err := s.ModerateProduct(ctx, a, r.TargetID, "hide", note); err != nil {
			return nil, err
		}
	case "remove_review":
		if r.TargetType != domain.TargetReview {
			return nil, domain.Validation(map[string]string{"action": "not_applicable"})
		}
		rv, err := s.r.Reviews.Get(ctx, r.TargetID)
		if err != nil {
			return nil, err
		}
		_ = s.r.Reviews.Update(ctx, rv.ID, bson.M{"$set": bson.M{"hidden": true}})
		s.refreshRatings(ctx, rv.ProductID, rv.ShopID)
		s.audit(ctx, a, "review.remove", domain.TargetReview, rv.ID, map[string]string{"reason": note})
	case "suspend_shop":
		if r.TargetType != domain.TargetShop {
			return nil, domain.Validation(map[string]string{"action": "not_applicable"})
		}
		if _, err := s.SetShopStatus(ctx, a, r.TargetID, domain.ShopSuspended, note); err != nil {
			return nil, err
		}
	case "block_user":
		if r.TargetType != domain.TargetUser {
			return nil, domain.Validation(map[string]string{"action": "not_applicable"})
		}
		if _, err := s.BlockUser(ctx, a, r.TargetID, note); err != nil {
			return nil, err
		}
	default:
		return nil, domain.Validation(map[string]string{"action": "invalid"})
	}
	now := s.now()
	if err := s.r.Reports.Update(ctx, id, bson.M{"$set": bson.M{"status": in.Decision, "decision": note, "action": in.Action, "reviewerId": a.UserID, "resolvedAt": now}}); err != nil {
		return nil, err
	}
	s.audit(ctx, a, "report."+in.Decision, "report", id, map[string]string{"action": in.Action, "note": note})
	s.notify(ctx, r.ReporterID, NReport, "Report reviewed", "Thank you. Your report was reviewed.", map[string]string{"reportId": id, "decision": in.Decision})
	r, _ = s.r.Reports.Get(ctx, id)
	v := s.reportView(ctx, r)
	return &v, nil
}

// ---- appeals (US-A14) ----

func (s *Service) AdminAppeals(ctx context.Context, a *Actor, status string, page, size int) (*Page[AppealView], error) {
	if err := requirePerm(a, domain.PermAppeals); err != nil {
		return nil, err
	}
	q := bson.M{}
	if status != "" {
		q["status"] = status
	}
	pg := repository.NewPaging(page, size)
	items, total, err := s.r.Appeals.Page(ctx, q, []datastore.SortField{desc("createdAt"), asc("_id")}, pg)
	if err != nil {
		return nil, err
	}
	out := &Page[AppealView]{Total: total, Page: pg.Page, PageSize: pg.Size, Items: []AppealView{}}
	for i := range items {
		out.Items = append(out.Items, s.appealView(ctx, &items[i]))
	}
	return out, nil
}

// DecideAppeal: approval restores access within the admin's permissions; access is never
// restored without a decision (US-B11 #3).
func (s *Service) DecideAppeal(ctx context.Context, a *Actor, id, decision, note string) (*AppealView, error) {
	if err := requirePerm(a, domain.PermAppeals); err != nil {
		return nil, err
	}
	if decision != domain.AppealApproved && decision != domain.AppealRejected {
		return nil, domain.Validation(map[string]string{"decision": "invalid"})
	}
	ap, err := s.r.Appeals.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if ap.Status != domain.AppealPending {
		return nil, domain.ErrConflict
	}
	note = clean(note, 1000)
	if decision == domain.AppealApproved {
		switch ap.TargetType {
		case domain.AppealAccount:
			if err := requirePerm(a, domain.PermUsers); err != nil {
				return nil, err
			}
			if _, err := s.UnblockUser(ctx, a, ap.UserID, "appeal approved"); err != nil && err != domain.ErrNotFound {
				return nil, err
			}
		case domain.AppealShop:
			if err := requirePerm(a, domain.PermShops); err != nil {
				return nil, err
			}
			if _, err := s.SetShopStatus(ctx, a, ap.TargetID, domain.ShopActive, ""); err != nil {
				return nil, err
			}
		}
	}
	now := s.now()
	if err := s.r.Appeals.Update(ctx, id, bson.M{"$set": bson.M{"status": decision, "decision": note, "reviewerId": a.UserID, "decidedAt": now}}); err != nil {
		return nil, err
	}
	s.audit(ctx, a, "appeal."+decision, "appeal", id, map[string]string{"note": note, "target": ap.TargetType})
	s.notify(ctx, ap.UserID, NAppealDecision, "Appeal decision", "Your appeal was "+decision+". "+note, map[string]string{"appealId": id, "decision": decision})
	ap, _ = s.r.Appeals.Get(ctx, id)
	v := s.appealView(ctx, ap)
	return &v, nil
}

// ---- categories (FR-3.7, US-A9) ----

type CategoryInput struct {
	Name        string `json:"name"`
	NameRU      string `json:"nameRu"`
	Description string `json:"description"`
	Active      *bool  `json:"active"`
}

func (s *Service) CreateCategory(ctx context.Context, a *Actor, in CategoryInput) (*CategoryView, error) {
	if err := requirePerm(a, domain.PermCategories); err != nil {
		return nil, err
	}
	name := clean(in.Name, 60)
	if name == "" {
		return nil, domain.Validation(map[string]string{"name": "required"})
	}
	now := s.now()
	c := domain.Category{ID: repository.NewID(), Name: name, NameRU: clean(in.NameRU, 60), Description: clean(in.Description, 300), Active: in.Active == nil || *in.Active, CreatedBy: a.UserID, CreatedAt: now, UpdatedAt: now}
	if err := s.r.Categories.Insert(ctx, &c); err != nil {
		if repository.IsDuplicate(err) {
			return nil, domain.Validation(map[string]string{"name": "duplicate"})
		}
		return nil, err
	}
	s.audit(ctx, a, "category.create", "category", c.ID, map[string]string{"name": name})
	v := categoryView(&c)
	return &v, nil
}

func (s *Service) UpdateCategory(ctx context.Context, a *Actor, id string, in CategoryInput) (*CategoryView, error) {
	if err := requirePerm(a, domain.PermCategories); err != nil {
		return nil, err
	}
	set := bson.M{"updatedAt": s.now()}
	if n := clean(in.Name, 60); n != "" {
		set["name"] = n
	}
	set["nameRu"] = clean(in.NameRU, 60)
	set["description"] = clean(in.Description, 300)
	if in.Active != nil {
		set["active"] = *in.Active
	}
	if err := s.r.Categories.Update(ctx, id, bson.M{"$set": set}); err != nil {
		if repository.IsDuplicate(err) {
			return nil, domain.Validation(map[string]string{"name": "duplicate"})
		}
		return nil, err
	}
	s.audit(ctx, a, "category.update", "category", id, map[string]string{"name": in.Name})
	c, err := s.r.Categories.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	v := categoryView(c)
	return &v, nil
}

// ---- audit (US-A11) — read only ----

type AuditView struct {
	ID         string            `json:"id"`
	AdminID    string            `json:"adminId"`
	AdminEmail string            `json:"adminEmail"`
	Action     string            `json:"action"`
	TargetType string            `json:"targetType"`
	TargetID   string            `json:"targetId"`
	Details    map[string]string `json:"details"`
	CreatedAt  time.Time         `json:"createdAt"`
}

func (s *Service) AuditLog(ctx context.Context, a *Actor, adminID, action string, page, size int) (*Page[AuditView], error) {
	if err := requirePerm(a, domain.PermAudit); err != nil {
		return nil, err
	}
	q := bson.M{}
	if adminID != "" {
		q["adminId"] = adminID
	}
	if action != "" {
		q["action"] = bson.M{"$regex": "^" + regexEscape(action)}
	}
	pg := repository.NewPaging(page, size)
	items, total, err := s.r.Audit.Page(ctx, q, []datastore.SortField{desc("createdAt"), desc("_id")}, pg)
	if err != nil {
		return nil, err
	}
	out := &Page[AuditView]{Total: total, Page: pg.Page, PageSize: pg.Size, Items: []AuditView{}}
	for _, e := range items {
		d := e.Details
		if d == nil {
			d = map[string]string{}
		}
		out.Items = append(out.Items, AuditView{ID: e.ID, AdminID: e.AdminID, AdminEmail: e.AdminEmail, Action: e.Action, TargetType: e.TargetType, TargetID: e.TargetID, Details: d, CreatedAt: e.CreatedAt})
	}
	return out, nil
}

type SecurityEventView struct {
	ID        string    `json:"id"`
	UserID    string    `json:"userId,omitempty"`
	Email     string    `json:"email,omitempty"`
	Type      string    `json:"type"`
	IP        string    `json:"ip,omitempty"`
	Details   string    `json:"details,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

func (s *Service) SecurityEvents(ctx context.Context, a *Actor, typ string, page, size int) (*Page[SecurityEventView], error) {
	if err := requirePerm(a, domain.PermAudit); err != nil {
		return nil, err
	}
	q := bson.M{}
	if typ != "" {
		q["type"] = typ
	}
	pg := repository.NewPaging(page, size)
	items, total, err := s.r.Security.Page(ctx, q, []datastore.SortField{desc("createdAt"), desc("_id")}, pg)
	if err != nil {
		return nil, err
	}
	out := &Page[SecurityEventView]{Total: total, Page: pg.Page, PageSize: pg.Size, Items: []SecurityEventView{}}
	for _, e := range items {
		out.Items = append(out.Items, SecurityEventView{ID: e.ID, UserID: e.UserID, Email: e.Email, Type: e.Type, IP: e.IP, Details: e.Details, CreatedAt: e.CreatedAt})
	}
	return out, nil
}

// ---- platform statistics (US-A10, proposed metrics) ----

type PlatformStats struct {
	From                 time.Time `json:"from"`
	To                   time.Time `json:"to"`
	Users                int64     `json:"users"`
	NewUsers             int64     `json:"newUsers"`
	Florists             int64     `json:"florists"`
	ActiveShops          int64     `json:"activeShops"`
	PendingVerifications int64     `json:"pendingVerifications"`
	OpenReports          int64     `json:"openReports"`
	PendingAppeals       int64     `json:"pendingAppeals"`
	Orders               int64     `json:"orders"`
	DeliveredOrders      int64     `json:"deliveredOrders"`
	CancelledOrders      int64     `json:"cancelledOrders"`
	Turnover             int64     `json:"turnover"` // delivered orders in the period
	Currency             string    `json:"currency"`
}

func (s *Service) PlatformStats(ctx context.Context, a *Actor, from, to time.Time) (*PlatformStats, error) {
	if err := requirePerm(a, domain.PermStats); err != nil {
		return nil, err
	}
	from, to = periodOrDefault(from, to, s.now())
	period := bson.M{"$gte": from, "$lte": to}
	notAdmin := bson.M{"$nin": bson.A{domain.RoleAdmin, domain.RoleSuperAdmin}}
	st := &PlatformStats{From: from, To: to, Currency: s.Cfg.BaseCurrency}
	st.Users, _ = s.r.Users.Count(ctx, bson.M{"roles": notAdmin, "status": bson.M{"$ne": domain.UserDeleted}})
	st.NewUsers, _ = s.r.Users.Count(ctx, bson.M{"roles": notAdmin, "createdAt": period})
	st.Florists, _ = s.r.Users.Count(ctx, bson.M{"roles": domain.RoleFlorist, "status": domain.UserActive})
	st.ActiveShops, _ = s.r.Shops.Count(ctx, bson.M{"status": domain.ShopActive})
	st.PendingVerifications, _ = s.r.Verifications.Count(ctx, bson.M{"status": domain.VerificationPending})
	st.OpenReports, _ = s.r.Reports.Count(ctx, bson.M{"status": domain.ReportOpen})
	st.PendingAppeals, _ = s.r.Appeals.Count(ctx, bson.M{"status": domain.AppealPending})
	st.Orders, _ = s.r.Orders.Count(ctx, bson.M{"createdAt": period})
	st.CancelledOrders, _ = s.r.Orders.Count(ctx, bson.M{"createdAt": period, "status": domain.OrderCancelled})
	delivered, _ := s.r.Orders.List(ctx, bson.M{"createdAt": period, "status": domain.OrderDelivered}, dsNone)
	st.DeliveredOrders = int64(len(delivered))
	for _, o := range delivered {
		st.Turnover += o.Total
	}
	return st, nil
}

// ---- Super Admin: admin accounts & permissions (FR-1.5, US-SA2, US-SA3) ----

type AdminAccountView struct {
	ID           string     `json:"id"`
	Email        string     `json:"email"`
	FirstName    string     `json:"firstName"`
	LastName     string     `json:"lastName"`
	Roles        []string   `json:"roles"`
	Status       string     `json:"status"`
	Permissions  []string   `json:"permissions"`
	TwoFactorSet bool       `json:"twoFactorSet"`
	LockedUntil  *time.Time `json:"lockedUntil,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
}

func (s *Service) adminAccountView(ctx context.Context, u *domain.User) AdminAccountView {
	return AdminAccountView{ID: u.ID, Email: u.Email, FirstName: u.FirstName, LastName: u.LastName, Roles: u.Roles, Status: u.Status,
		Permissions: s.permissionsOf(ctx, u), TwoFactorSet: u.TOTPConfirmed, LockedUntil: u.LockedUntil, CreatedAt: u.CreatedAt}
}

func requireSuper(a *Actor) error {
	if a == nil {
		return domain.ErrUnauthorized
	}
	if !a.IsSuperAdmin() || !a.MFA {
		return domain.ErrForbidden
	}
	return nil
}

func (s *Service) AdminAccounts(ctx context.Context, a *Actor) ([]AdminAccountView, error) {
	if err := requireSuper(a); err != nil {
		return nil, err
	}
	list, err := s.r.Users.List(ctx, bson.M{"roles": bson.M{"$in": bson.A{domain.RoleAdmin, domain.RoleSuperAdmin}}}, datastore.FindOpts{Sort: []datastore.SortField{asc("createdAt")}})
	if err != nil {
		return nil, err
	}
	out := []AdminAccountView{}
	for i := range list {
		out = append(out, s.adminAccountView(ctx, &list[i]))
	}
	return out, nil
}

type CreateAdminInput struct {
	FirstName   string   `json:"firstName"`
	LastName    string   `json:"lastName"`
	Email       string   `json:"email"`
	Password    string   `json:"password"` // temporary; the admin sets up 2FA at first sign-in
	Permissions []string `json:"permissions"`
}

func validPerms(in []string) ([]string, bool) {
	out := []string{}
	seen := map[string]bool{}
	for _, p := range in {
		if !contains(domain.AllPermissions, p) {
			return nil, false
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out, true
}

// CreateAdmin: only the Super Admin creates subordinate admins (no public admin sign-up).
func (s *Service) CreateAdmin(ctx context.Context, a *Actor, in CreateAdminInput) (*AdminAccountView, error) {
	if err := requireSuper(a); err != nil {
		return nil, err
	}
	fe := fieldErrs{}
	email := normEmail(in.Email)
	if !validEmail(email) {
		fe.add("email", "invalid_email")
	}
	if clean(in.FirstName, 60) == "" {
		fe.add("firstName", "required")
	}
	if !validPassword(in.Password) {
		fe.add("password", "weak_password")
	}
	perms, ok := validPerms(in.Permissions)
	if !ok {
		fe.add("permissions", "invalid")
	}
	if err := fe.err(); err != nil {
		return nil, err
	}
	if _, err := s.r.UserByEmail(ctx, email); err == nil {
		return nil, domain.ErrEmailTaken
	}
	hash, err := security.HashPassword(in.Password)
	if err != nil {
		return nil, err
	}
	now := s.now()
	u := domain.User{ID: repository.NewID(), Email: email, PasswordHash: hash, FirstName: clean(in.FirstName, 60), LastName: clean(in.LastName, 60),
		Roles: []string{domain.RoleAdmin}, Status: domain.UserActive, Addresses: []domain.Address{}, CreatedBy: a.UserID,
		Preferences: domain.Preferences{Language: "en", Currency: s.Cfg.BaseCurrency, Notifications: domain.NotificationPrefs{Push: true}}, CreatedAt: now, UpdatedAt: now}
	p := domain.AdminPermissions{ID: u.ID, AdminID: u.ID, Permissions: perms, AssignedBy: a.UserID, UpdatedAt: now}
	err = s.r.Store.WithTx(ctx, func(ctx context.Context) error {
		if err := s.r.Users.Insert(ctx, &u); err != nil {
			return err
		}
		return s.r.AdminPerms.Insert(ctx, &p)
	})
	if err != nil {
		if repository.IsDuplicate(err) {
			return nil, domain.ErrEmailTaken
		}
		return nil, err
	}
	s.audit(ctx, a, "admin.create", domain.TargetUser, u.ID, map[string]string{"email": email, "permissions": strings.Join(perms, ",")})
	v := s.adminAccountView(ctx, &u)
	return &v, nil
}

// SetAdminPermissions assigns, changes or revokes permissions; the API checks current
// permissions on every request, so revocation is immediate (US-SA3 #2).
func (s *Service) SetAdminPermissions(ctx context.Context, a *Actor, id string, perms []string) (*AdminAccountView, error) {
	if err := requireSuper(a); err != nil {
		return nil, err
	}
	u, err := s.r.Users.Get(ctx, id)
	if err != nil || !u.HasRole(domain.RoleAdmin) {
		return nil, domain.ErrNotFound // the Super Admin's own full access can't be changed
	}
	clean, ok := validPerms(perms)
	if !ok {
		return nil, domain.Validation(map[string]string{"permissions": "invalid"})
	}
	old := s.permissionsOf(ctx, u)
	if err := s.r.AdminPerms.Upsert(ctx, bson.M{"adminId": id}, bson.M{"$set": bson.M{"permissions": clean, "assignedBy": a.UserID, "updatedAt": s.now()}, "$setOnInsert": bson.M{"_id": id}}); err != nil {
		return nil, err
	}
	s.audit(ctx, a, "admin.permissions", domain.TargetUser, id, map[string]string{"from": strings.Join(old, ","), "to": strings.Join(clean, ",")})
	u, _ = s.r.Users.Get(ctx, id)
	v := s.adminAccountView(ctx, u)
	return &v, nil
}

// ResetAdminTwoFactor lets the Super Admin re-enrol a subordinate admin's authenticator.
func (s *Service) ResetAdminTwoFactor(ctx context.Context, a *Actor, id string) (*AdminAccountView, error) {
	if err := requireSuper(a); err != nil {
		return nil, err
	}
	u, err := s.r.Users.Get(ctx, id)
	if err != nil || !u.HasRole(domain.RoleAdmin) {
		return nil, domain.ErrNotFound
	}
	if err := s.r.Users.Update(ctx, id, bson.M{"$set": bson.M{"totpConfirmed": false}, "$unset": bson.M{"totpSecretEnc": ""}}); err != nil {
		return nil, err
	}
	_ = s.revokeAll(ctx, id)
	s.audit(ctx, a, "admin.reset_2fa", domain.TargetUser, id, nil)
	u, _ = s.r.Users.Get(ctx, id)
	v := s.adminAccountView(ctx, u)
	return &v, nil
}

// EnsureSuperAdmin creates the single Super Admin at initial setup (FR-1.4). It is called
// from cmd/seed-superadmin by the developer, never from a public endpoint.
func (s *Service) EnsureSuperAdmin(ctx context.Context, email, password, first, last string) (string, bool, error) {
	email = normEmail(email)
	if n, _ := s.r.Users.Count(ctx, bson.M{"roles": domain.RoleSuperAdmin}); n > 0 {
		u, err := s.r.Users.FindOne(ctx, bson.M{"roles": domain.RoleSuperAdmin})
		if err != nil {
			return "", false, err
		}
		return u.ID, false, nil
	}
	if !validEmail(email) || !validPassword(password) {
		return "", false, domain.Validation(map[string]string{"email": "invalid_or_weak_password"})
	}
	hash, err := security.HashPassword(password)
	if err != nil {
		return "", false, err
	}
	now := s.now()
	u := domain.User{ID: repository.NewID(), Email: email, PasswordHash: hash, FirstName: first, LastName: last, Roles: []string{domain.RoleSuperAdmin},
		Status: domain.UserActive, Addresses: []domain.Address{}, Preferences: domain.Preferences{Language: "en", Currency: s.Cfg.BaseCurrency, Notifications: domain.NotificationPrefs{Push: true}},
		CreatedBy: "setup", CreatedAt: now, UpdatedAt: now}
	if err := s.r.Users.Insert(ctx, &u); err != nil {
		return "", false, err
	}
	s.audit(ctx, &Actor{UserID: "setup", Email: "setup"}, "superadmin.create", domain.TargetUser, u.ID, map[string]string{"email": email})
	return u.ID, true, nil
}
