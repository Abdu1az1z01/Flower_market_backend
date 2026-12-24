package service

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Abdu1az1z01/flower_market_backend/internal/datastore"
	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/repository"
)

// ---------- Seller dashboard: statistics, reviews, payouts (US-S6, US-S7) ----------

type DayPoint struct {
	Date    string `json:"date"`
	Orders  int    `json:"orders"`
	Revenue int64  `json:"revenue"`
}

type SellerStats struct {
	From               time.Time  `json:"from"`
	To                 time.Time  `json:"to"`
	Orders             int        `json:"orders"` // suborders received in the period (not cancelled)
	Completed          int        `json:"completed"`
	Cancelled          int        `json:"cancelled"`
	Revenue            int64      `json:"revenue"` // gross value of completed suborders
	CustomOrders       int        `json:"customOrders"`
	CustomRevenue      int64      `json:"customRevenue"`
	OpenSuborders      int64      `json:"openSuborders"`
	NewSuborders       int64      `json:"newSuborders"`
	OpenCustomRequests int64      `json:"openCustomRequests"`
	ProductsOutOfStock int64      `json:"productsOutOfStock"`
	RatingAvg          float64    `json:"ratingAvg"`
	RatingCount        int        `json:"ratingCount"`
	Currency           string     `json:"currency"`
	Daily              []DayPoint `json:"daily"`
	// Net payouts and commissions are not computed until settlement is approved (US-S7 #2).
	NetPayoutsTBD bool `json:"netPayoutsTbd"`
}

func periodOrDefault(from, to time.Time, now time.Time) (time.Time, time.Time) {
	if to.IsZero() {
		to = now
	}
	if from.IsZero() || !from.Before(to) {
		from = to.AddDate(0, 0, -30)
	}
	if to.Sub(from) > 366*24*time.Hour {
		from = to.AddDate(-1, 0, 0)
	}
	return from, to
}

func (s *Service) SellerStats(ctx context.Context, a *Actor, from, to time.Time) (*SellerStats, error) {
	sh, err := s.activeShopFor(ctx, a)
	if err != nil {
		return nil, err
	}
	from, to = periodOrDefault(from, to, s.now())
	st := &SellerStats{From: from, To: to, Currency: s.Cfg.BaseCurrency, RatingAvg: sh.RatingAvg, RatingCount: sh.RatingCount, Daily: []DayPoint{}, NetPayoutsTBD: s.Cfg.CommissionPercent == 0}
	subs, err := s.r.Suborders.List(ctx, bson.M{"shopId": sh.ID, "visibleToSeller": true, "createdAt": bson.M{"$gte": from, "$lte": to}}, dsNone)
	if err != nil {
		return nil, err
	}
	daily := map[string]*DayPoint{}
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		k := d.Format("2006-01-02")
		daily[k] = &DayPoint{Date: k}
		st.Daily = append(st.Daily, DayPoint{Date: k})
	}
	for _, so := range subs {
		k := so.CreatedAt.Format("2006-01-02")
		switch so.Status {
		case domain.SubCancelled:
			st.Cancelled++
			continue
		case domain.SubCompleted:
			st.Completed++
			st.Revenue += so.Subtotal
			if dp, ok := daily[k]; ok {
				dp.Revenue += so.Subtotal
			}
		}
		st.Orders++
		if dp, ok := daily[k]; ok {
			dp.Orders++
		}
	}
	for i := range st.Daily {
		st.Daily[i] = *daily[st.Daily[i].Date]
	}
	cos, _ := s.r.CustomOrders.List(ctx, bson.M{"shopId": sh.ID, "status": domain.CustomOrderCompleted, "updatedAt": bson.M{"$gte": from, "$lte": to}}, dsNone)
	for _, co := range cos {
		st.CustomOrders++
		st.CustomRevenue += co.Amount
	}
	st.OpenSuborders, _ = s.r.Suborders.Count(ctx, bson.M{"shopId": sh.ID, "visibleToSeller": true, "status": bson.M{"$in": bson.A{domain.SubPending, domain.SubAccepted, domain.SubPreparing, domain.SubReady}}})
	st.NewSuborders, _ = s.r.Suborders.Count(ctx, bson.M{"shopId": sh.ID, "visibleToSeller": true, "status": domain.SubPending})
	st.OpenCustomRequests, _ = s.r.CustomRequests.Count(ctx, bson.M{"shopId": sh.ID, "status": domain.CustomRequestOpen})
	st.ProductsOutOfStock, _ = s.r.Products.Count(ctx, bson.M{"shopId": sh.ID, "status": bson.M{"$ne": domain.ProductDeleted}, "variants": bson.M{"$elemMatch": bson.M{"stockStatus": domain.StockOut}}})
	return st, nil
}

// SellerReviews: florists read reviews of their own products; they can't edit them.
func (s *Service) SellerReviews(ctx context.Context, a *Actor, page, size int) (*Page[ReviewView], error) {
	if err := requireFlorist(a); err != nil {
		return nil, err
	}
	pg := repository.NewPaging(page, size)
	items, total, err := s.r.Reviews.Page(ctx, bson.M{"shopId": a.ShopID, "hidden": false}, []datastore.SortField{desc("createdAt"), asc("_id")}, pg)
	if err != nil {
		return nil, err
	}
	out := &Page[ReviewView]{Total: total, Page: pg.Page, PageSize: pg.Size, Items: []ReviewView{}}
	for i := range items {
		out.Items = append(out.Items, reviewView(&items[i]))
	}
	return out, nil
}

type PayoutView struct {
	ID            string    `json:"id"`
	SuborderID    string    `json:"suborderId,omitempty"`
	CustomOrderID string    `json:"customOrderId,omitempty"`
	Gross         int64     `json:"gross"`
	Commission    int64     `json:"commission"`
	Net           int64     `json:"net"`
	Currency      string    `json:"currency"`
	Method        string    `json:"method"`
	Status        string    `json:"status"`
	CreatedAt     time.Time `json:"createdAt"`
}

func (s *Service) SellerPayouts(ctx context.Context, a *Actor, page, size int) (*Page[PayoutView], error) {
	if err := requireFlorist(a); err != nil {
		return nil, err
	}
	pg := repository.NewPaging(page, size)
	items, total, err := s.r.Payouts.Page(ctx, bson.M{"shopId": a.ShopID}, []datastore.SortField{desc("createdAt"), asc("_id")}, pg)
	if err != nil {
		return nil, err
	}
	out := &Page[PayoutView]{Total: total, Page: pg.Page, PageSize: pg.Size, Items: []PayoutView{}}
	for _, p := range items {
		out.Items = append(out.Items, PayoutView{ID: p.ID, SuborderID: p.SuborderID, CustomOrderID: p.CustomOrderID, Gross: p.Gross, Commission: p.Commission, Net: p.Net, Currency: p.Currency, Method: p.Method, Status: p.Status, CreatedAt: p.CreatedAt})
	}
	return out, nil
}
