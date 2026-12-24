package service

import (
	"context"
	"math"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Abdu1az1z01/flower_market_backend/internal/datastore"
	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/repository"
	"github.com/Abdu1az1z01/flower_market_backend/internal/security"
)

// ---------- Reviews (FR-7.1, FR-7.2), reports (FR-7.3), appeals (FR-7.4) ----------

type ReviewView struct {
	ID         string    `json:"id"`
	ProductID  string    `json:"productId"`
	ShopID     string    `json:"shopId"`
	AuthorName string    `json:"authorName"`
	Rating     int       `json:"rating"`
	Text       string    `json:"text"`
	Verified   bool      `json:"verifiedPurchase"`
	CreatedAt  time.Time `json:"createdAt"`
}

func reviewView(r *domain.Review) ReviewView {
	return ReviewView{ID: r.ID, ProductID: r.ProductID, ShopID: r.ShopID, AuthorName: r.AuthorName, Rating: r.Rating, Text: r.Text, Verified: true, CreatedAt: r.CreatedAt}
}

type ReviewInput struct {
	ProductID  string `json:"productId"`
	SuborderID string `json:"suborderId"`
	Rating     int    `json:"rating"`
	Text       string `json:"text"`
}

// CreateReview: only a customer who received this product in this suborder may review;
// one review per customer + product + suborder (unique index), a new purchase allows a new one.
func (s *Service) CreateReview(ctx context.Context, a *Actor, in ReviewInput) (*ReviewView, error) {
	if err := requireShopper(a); err != nil {
		return nil, err
	}
	if in.Rating < 1 || in.Rating > 5 {
		return nil, domain.Validation(map[string]string{"rating": "out_of_range"})
	}
	so, err := s.r.Suborders.Get(ctx, in.SuborderID)
	if err != nil || so.CustomerID != a.UserID || so.Status != domain.SubCompleted {
		return nil, domain.ErrNotPurchased
	}
	if so.SellerID == a.UserID {
		return nil, domain.ErrNotPurchased // no reviews of own products
	}
	bought := false
	for _, it := range so.Items {
		if it.ProductID == in.ProductID {
			bought = true
		}
	}
	if !bought {
		return nil, domain.ErrNotPurchased
	}
	u, err := s.r.Users.Get(ctx, a.UserID)
	if err != nil {
		return nil, err
	}
	author := u.FirstName
	if u.LastName != "" {
		author += " " + string([]rune(u.LastName)[0]) + "."
	}
	r := domain.Review{ID: repository.NewID(), CustomerID: a.UserID, AuthorName: author, ProductID: in.ProductID, ShopID: so.ShopID, SuborderID: so.ID,
		Rating: in.Rating, Text: clean(in.Text, 2000), CreatedAt: s.now()}
	if err := s.r.Reviews.Insert(ctx, &r); err != nil {
		if repository.IsDuplicate(err) {
			return nil, domain.ErrAlreadyReviewed
		}
		return nil, err
	}
	s.refreshRatings(ctx, r.ProductID, r.ShopID)
	v := reviewView(&r)
	return &v, nil
}

// refreshRatings recomputes product and shop averages from visible reviews.
func (s *Service) refreshRatings(ctx context.Context, productID, shopID string) {
	avg := func(f bson.M) (float64, int) {
		list, err := s.r.Reviews.List(ctx, f, dsNone)
		if err != nil || len(list) == 0 {
			return 0, 0
		}
		sum := 0
		for _, r := range list {
			sum += r.Rating
		}
		return math.Round(float64(sum)/float64(len(list))*10) / 10, len(list)
	}
	if productID != "" {
		a, n := avg(bson.M{"productId": productID, "hidden": false})
		_ = s.r.Products.Update(ctx, productID, bson.M{"$set": bson.M{"ratingAvg": a, "ratingCount": n}})
	}
	if shopID != "" {
		a, n := avg(bson.M{"shopId": shopID, "hidden": false})
		_ = s.r.Shops.Update(ctx, shopID, bson.M{"$set": bson.M{"ratingAvg": a, "ratingCount": n}})
	}
}

func (s *Service) ProductReviews(ctx context.Context, productID string, page, size int) (*Page[ReviewView], error) {
	pg := repository.NewPaging(page, size)
	items, total, err := s.r.Reviews.Page(ctx, bson.M{"productId": productID, "hidden": false}, []datastore.SortField{desc("createdAt"), asc("_id")}, pg)
	if err != nil {
		return nil, err
	}
	out := &Page[ReviewView]{Total: total, Page: pg.Page, PageSize: pg.Size, Items: []ReviewView{}}
	for i := range items {
		out.Items = append(out.Items, reviewView(&items[i]))
	}
	return out, nil
}

// ReviewableItem lists purchases the customer can still review.
type ReviewableItem struct {
	SuborderID  string    `json:"suborderId"`
	OrderID     string    `json:"orderId"`
	ProductID   string    `json:"productId"`
	ProductName string    `json:"productName"`
	ShopName    string    `json:"shopName"`
	ImageURL    string    `json:"imageUrl,omitempty"`
	CompletedAt time.Time `json:"completedAt"`
}

func (s *Service) Reviewable(ctx context.Context, a *Actor) ([]ReviewableItem, error) {
	if err := requireShopper(a); err != nil {
		return nil, err
	}
	subs, err := s.r.Suborders.List(ctx, bson.M{"customerId": a.UserID, "status": domain.SubCompleted}, datastore.FindOpts{Sort: []datastore.SortField{desc("updatedAt")}, Limit: 50})
	if err != nil {
		return nil, err
	}
	out := []ReviewableItem{}
	for _, so := range subs {
		for _, it := range so.Items {
			if n, _ := s.r.Reviews.Count(ctx, bson.M{"customerId": a.UserID, "productId": it.ProductID, "suborderId": so.ID}); n > 0 {
				continue
			}
			ri := ReviewableItem{SuborderID: so.ID, OrderID: so.MasterOrderID, ProductID: it.ProductID, ProductName: it.ProductName, ShopName: so.ShopName, CompletedAt: so.UpdatedAt}
			if it.ImageKey != "" {
				ri.ImageURL = s.publicURL(it.ImageKey)
			}
			out = append(out, ri)
		}
	}
	return out, nil
}

// ---------- reports ----------

type ReportInput struct {
	TargetType string `json:"targetType"` // product | shop | user | review
	TargetID   string `json:"targetId"`
	Reason     string `json:"reason"`
	Details    string `json:"details"`
}

type ReportView struct {
	ID          string     `json:"id"`
	ReporterID  string     `json:"reporterId"`
	Reporter    string     `json:"reporter,omitempty"`
	TargetType  string     `json:"targetType"`
	TargetID    string     `json:"targetId"`
	TargetLabel string     `json:"targetLabel,omitempty"`
	Reason      string     `json:"reason"`
	Details     string     `json:"details"`
	Status      string     `json:"status"`
	Decision    string     `json:"decision,omitempty"`
	Action      string     `json:"action,omitempty"`
	ResolvedAt  *time.Time `json:"resolvedAt,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
}

func (s *Service) CreateReport(ctx context.Context, a *Actor, in ReportInput) (*ReportView, error) {
	if err := requireShopper(a); err != nil {
		return nil, err
	}
	fe := fieldErrs{}
	in.Reason = clean(in.Reason, 100)
	if in.Reason == "" {
		fe.add("reason", "required")
	}
	switch in.TargetType {
	case domain.TargetProduct:
		if _, err := s.r.Products.Get(ctx, in.TargetID); err != nil {
			fe.add("targetId", "not_found")
		}
	case domain.TargetShop:
		if _, err := s.r.Shops.Get(ctx, in.TargetID); err != nil {
			fe.add("targetId", "not_found")
		}
	case domain.TargetUser:
		if u, err := s.r.Users.Get(ctx, in.TargetID); err != nil || u.IsAdmin() || u.ID == a.UserID {
			fe.add("targetId", "not_found")
		}
	case domain.TargetReview:
		if _, err := s.r.Reviews.Get(ctx, in.TargetID); err != nil {
			fe.add("targetId", "not_found")
		}
	default:
		fe.add("targetType", "invalid")
	}
	if err := fe.err(); err != nil {
		return nil, err
	}
	r := domain.Report{ID: repository.NewID(), ReporterID: a.UserID, TargetType: in.TargetType, TargetID: in.TargetID, Reason: in.Reason,
		Details: clean(in.Details, 2000), Status: domain.ReportOpen, CreatedAt: s.now()}
	if err := s.r.Reports.Insert(ctx, &r); err != nil {
		return nil, err
	}
	s.notifyAdmins(ctx, domain.PermReports, NReport, "New report", "A "+in.TargetType+" was reported: "+in.Reason, map[string]string{"reportId": r.ID})
	v := s.reportView(ctx, &r)
	return &v, nil
}

func (s *Service) reportView(ctx context.Context, r *domain.Report) ReportView {
	v := ReportView{ID: r.ID, ReporterID: r.ReporterID, TargetType: r.TargetType, TargetID: r.TargetID, Reason: r.Reason, Details: r.Details, Status: r.Status,
		Decision: r.Decision, Action: r.Action, ResolvedAt: r.ResolvedAt, CreatedAt: r.CreatedAt}
	if u, err := s.r.Users.Get(ctx, r.ReporterID); err == nil {
		v.Reporter = fullName(u)
	}
	switch r.TargetType {
	case domain.TargetProduct:
		if p, err := s.r.Products.Get(ctx, r.TargetID); err == nil {
			v.TargetLabel = p.Name + " · " + p.ShopName
		}
	case domain.TargetShop:
		if sh, err := s.r.Shops.Get(ctx, r.TargetID); err == nil {
			v.TargetLabel = sh.Name
		}
	case domain.TargetUser:
		if u, err := s.r.Users.Get(ctx, r.TargetID); err == nil {
			v.TargetLabel = fullName(u)
		}
	case domain.TargetReview:
		if rv, err := s.r.Reviews.Get(ctx, r.TargetID); err == nil {
			v.TargetLabel = "“" + clean(rv.Text, 80) + "”"
		}
	}
	return v
}

func (s *Service) MyReports(ctx context.Context, a *Actor) ([]ReportView, error) {
	list, err := s.r.Reports.List(ctx, bson.M{"reporterId": a.UserID}, datastore.FindOpts{Sort: []datastore.SortField{desc("createdAt")}, Limit: 100})
	if err != nil {
		return nil, err
	}
	out := []ReportView{}
	for i := range list {
		out = append(out, s.reportView(ctx, &list[i]))
	}
	return out, nil
}

// ---------- appeals ----------

type AppealView struct {
	ID          string     `json:"id"`
	UserID      string     `json:"userId"`
	UserName    string     `json:"userName,omitempty"`
	UserEmail   string     `json:"userEmail,omitempty"`
	TargetType  string     `json:"targetType"`
	TargetID    string     `json:"targetId"`
	TargetLabel string     `json:"targetLabel,omitempty"`
	BlockReason string     `json:"blockReason,omitempty"`
	Reason      string     `json:"reason"`
	Status      string     `json:"status"`
	Decision    string     `json:"decision,omitempty"`
	DecidedAt   *time.Time `json:"decidedAt,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
}

func (s *Service) appealView(ctx context.Context, ap *domain.Appeal) AppealView {
	v := AppealView{ID: ap.ID, UserID: ap.UserID, TargetType: ap.TargetType, TargetID: ap.TargetID, Reason: ap.Reason, Status: ap.Status, Decision: ap.Decision, DecidedAt: ap.DecidedAt, CreatedAt: ap.CreatedAt}
	if u, err := s.r.Users.Get(ctx, ap.UserID); err == nil {
		v.UserName, v.UserEmail = fullName(u), u.Email
		if ap.TargetType == domain.AppealAccount {
			v.TargetLabel, v.BlockReason = fullName(u), u.BlockReason
		}
	}
	if ap.TargetType == domain.AppealShop {
		if sh, err := s.r.Shops.Get(ctx, ap.TargetID); err == nil {
			v.TargetLabel, v.BlockReason = sh.Name, sh.StatusReason
		}
	}
	return v
}

func (s *Service) createAppeal(ctx context.Context, u *domain.User, targetType, targetID, reason string) (*AppealView, error) {
	reason = clean(reason, 2000)
	if reason == "" {
		return nil, domain.Validation(map[string]string{"reason": "required"})
	}
	if n, _ := s.r.Appeals.Count(ctx, bson.M{"userId": u.ID, "targetType": targetType, "status": domain.AppealPending}); n > 0 {
		return nil, domain.Errf(409, "appeal_pending", "You already have an open appeal")
	}
	ap := domain.Appeal{ID: repository.NewID(), UserID: u.ID, TargetType: targetType, TargetID: targetID, Reason: reason, Status: domain.AppealPending, CreatedAt: s.now()}
	if err := s.r.Appeals.Insert(ctx, &ap); err != nil {
		return nil, err
	}
	perm := domain.PermAppeals
	s.notifyAdmins(ctx, perm, NAppeal, "New appeal", fullName(u)+" appealed a "+targetType+" restriction.", map[string]string{"appealId": ap.ID})
	v := s.appealView(ctx, &ap)
	return &v, nil
}

// BlockedAppeal lets a blocked user appeal without an active session (US-B11 #1): the
// email and password prove identity, but no tokens are issued.
func (s *Service) BlockedAppeal(ctx context.Context, email, password, reason, ip string) (*AppealView, error) {
	u, err := s.r.UserByEmail(ctx, email)
	if err != nil {
		security.BurnPasswordCheck(password)
		return nil, domain.ErrBadCredentials
	}
	if !security.CheckPassword(u.PasswordHash, password) {
		return nil, s.loginFailed(ctx, u, ip)
	}
	if u.Status != domain.UserBlocked {
		return nil, domain.Errf(409, "not_blocked", "This account isn't blocked")
	}
	return s.createAppeal(ctx, u, domain.AppealAccount, u.ID, reason)
}

// ShopAppeal: a florist whose shop was suspended or blocked appeals with their normal session.
func (s *Service) ShopAppeal(ctx context.Context, a *Actor, reason string) (*AppealView, error) {
	if err := requireFlorist(a); err != nil {
		return nil, err
	}
	sh, err := s.r.Shops.Get(ctx, a.ShopID)
	if err != nil {
		return nil, err
	}
	if sh.Status != domain.ShopSuspended && sh.Status != domain.ShopBlocked {
		return nil, domain.Errf(409, "not_restricted", "Your shop isn't restricted")
	}
	u, err := s.r.Users.Get(ctx, a.UserID)
	if err != nil {
		return nil, err
	}
	return s.createAppeal(ctx, u, domain.AppealShop, sh.ID, reason)
}

func (s *Service) MyAppeals(ctx context.Context, a *Actor) ([]AppealView, error) {
	list, err := s.r.Appeals.List(ctx, bson.M{"userId": a.UserID}, datastore.FindOpts{Sort: []datastore.SortField{desc("createdAt")}})
	if err != nil {
		return nil, err
	}
	out := []AppealView{}
	for i := range list {
		out = append(out, s.appealView(ctx, &list[i]))
	}
	return out, nil
}
