package service

import (
	"context"
	"math"
	"regexp"
	"sort"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Abdu1az1z01/flower_market_backend/internal/datastore"
	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/repository"
)

// ---------- Search & recommendations (FR-2.1, FR-2.3, FR-2.5, FR-2.9) ----------

func regexEscape(s string) string { return regexp.QuoteMeta(clean(s, 80)) }

type SearchInput struct {
	Q          string   `json:"q"`
	CategoryID string   `json:"categoryId"`
	Flower     []string `json:"flower"`
	Occasion   []string `json:"occasion"`
	Color      []string `json:"color"`
	MinPrice   int64    `json:"minPrice"`
	MaxPrice   int64    `json:"maxPrice"`
	MinRating  float64  `json:"minRating"`
	ShopID     string   `json:"shopId"`
	Lat        *float64 `json:"lat"`
	Lng        *float64 `json:"lng"`
	RadiusKm   float64  `json:"radiusKm"`
	InStock    bool     `json:"inStock"`
	Discounted bool     `json:"discounted"`
	// Sort: popular (default) | rating | price_asc | price_desc | distance | newest
	Sort string `json:"sort"`
	Page int    `json:"page"`
	Size int    `json:"pageSize"`
}

// buyableFilter: only products that can be bought appear in the shared catalog.
func buyableFilter() bson.M {
	return bson.M{"status": domain.ProductPublished, "moderated": false, "shopStatus": domain.ShopActive}
}

func listOr(field string, vals []string) bson.M {
	in := bson.A{}
	for _, v := range cleanList(vals, 10, 40) {
		in = append(in, v)
	}
	return bson.M{field: bson.M{"$in": in}}
}

// Search combines every filter (US-B1). Distance filtering uses a bounding box in the
// query and an exact haversine check afterwards; a 2dsphere index can replace this later.
func (s *Service) Search(ctx context.Context, viewer *Actor, in SearchInput) (*Page[ProductView], error) {
	q := buyableFilter()
	and := bson.A{}
	if in.Q != "" {
		re := bson.M{"$regex": regexEscape(in.Q), "$options": "i"}
		and = append(and, bson.M{"$or": bson.A{bson.M{"name": re}, bson.M{"shopName": re}, bson.M{"flowerTypes": re}, bson.M{"description": re}}})
	}
	if in.CategoryID != "" {
		q["categoryId"] = in.CategoryID
	}
	if len(in.Flower) > 0 {
		and = append(and, listOr("flowerTypes", in.Flower))
	}
	if len(in.Occasion) > 0 {
		and = append(and, listOr("occasions", in.Occasion))
	}
	if len(in.Color) > 0 {
		and = append(and, listOr("colors", in.Color))
	}
	price := bson.M{}
	if in.MinPrice > 0 {
		price["$gte"] = in.MinPrice
	}
	if in.MaxPrice > 0 {
		price["$lte"] = in.MaxPrice
	}
	if len(price) > 0 {
		q["minPrice"] = price
	}
	if in.MinRating > 0 {
		q["ratingAvg"] = bson.M{"$gte": in.MinRating}
	}
	if in.ShopID != "" {
		q["shopId"] = in.ShopID
	}
	if in.InStock {
		q["variants"] = bson.M{"$elemMatch": bson.M{"stockStatus": domain.StockIn}}
	}
	if in.Discounted {
		q["discountPercent"] = bson.M{"$gt": 0}
	}
	var origin *domain.GeoPoint
	if in.Lat != nil && in.Lng != nil {
		origin = &domain.GeoPoint{Lat: *in.Lat, Lng: *in.Lng}
		if in.RadiusKm > 0 {
			dLat := in.RadiusKm / 111.0
			dLng := in.RadiusKm / (111.0 * math.Max(0.01, math.Cos(origin.Lat*math.Pi/180)))
			q["shopLoc.lat"] = bson.M{"$gte": origin.Lat - dLat, "$lte": origin.Lat + dLat}
			q["shopLoc.lng"] = bson.M{"$gte": origin.Lng - dLng, "$lte": origin.Lng + dLng}
		}
	}
	if len(and) > 0 {
		q["$and"] = and
	}
	pg := repository.NewPaging(in.Page, in.Size)

	// sort order: popularity and rating first (FR-2.3)
	var sortBy []datastore.SortField
	switch in.Sort {
	case "rating":
		sortBy = []datastore.SortField{desc("ratingAvg"), desc("ratingCount"), desc("soldCount")}
	case "price_asc":
		sortBy = []datastore.SortField{asc("minPrice")}
	case "price_desc":
		sortBy = []datastore.SortField{desc("minPrice")}
	case "newest":
		sortBy = []datastore.SortField{desc("createdAt")}
	default:
		sortBy = []datastore.SortField{desc("soldCount"), desc("ratingAvg"), desc("viewCount")}
	}
	sortBy = append(sortBy, asc("_id"))

	needsGeo := origin != nil && (in.RadiusKm > 0 || in.Sort == "distance")
	var items []domain.Product
	var total int64
	var err error
	if !needsGeo {
		items, total, err = s.r.Products.Page(ctx, q, sortBy, pg)
		if err != nil {
			return nil, err
		}
	} else {
		all, err := s.r.Products.List(ctx, q, datastore.FindOpts{Sort: sortBy, Limit: 2000})
		if err != nil {
			return nil, err
		}
		type pd struct {
			p domain.Product
			d float64
		}
		var kept []pd
		for _, p := range all {
			if p.ShopLoc == nil {
				continue // no invented positions (US-B23)
			}
			d := s.Maps.DistanceKm(*origin, *p.ShopLoc)
			if in.RadiusKm > 0 && d > in.RadiusKm {
				continue
			}
			kept = append(kept, pd{p, d})
		}
		if in.Sort == "distance" {
			sort.SliceStable(kept, func(i, j int) bool { return kept[i].d < kept[j].d })
		}
		total = int64(len(kept))
		start := min((pg.Page-1)*pg.Size, len(kept))
		end := min(start+pg.Size, len(kept))
		for _, k := range kept[start:end] {
			items = append(items, k.p)
		}
	}
	favs := s.favoriteSet(ctx, viewer)
	out := &Page[ProductView]{Total: total, Page: pg.Page, PageSize: pg.Size, Items: make([]ProductView, 0, len(items))}
	for i := range items {
		v := s.productView(&items[i], viewer)
		v.IsFavorite = favs[v.ID]
		if origin != nil && items[i].ShopLoc != nil {
			d := math.Round(s.Maps.DistanceKm(*origin, *items[i].ShopLoc)*10) / 10
			v.DistanceKm = &d
		}
		out.Items = append(out.Items, v)
	}
	return out, nil
}

func (s *Service) favoriteSet(ctx context.Context, viewer *Actor) map[string]bool {
	set := map[string]bool{}
	if viewer == nil || !viewer.CanShop() {
		return set
	}
	if fav, err := s.r.Favorites.FindOne(ctx, bson.M{"customerId": viewer.UserID}); err == nil {
		for _, id := range fav.ProductIDs {
			set[id] = true
		}
	}
	return set
}

type ShopSearchInput struct {
	Q        string   `json:"q"`
	City     string   `json:"city"`
	Lat      *float64 `json:"lat"`
	Lng      *float64 `json:"lng"`
	RadiusKm float64  `json:"radiusKm"`
	OpenNow  bool     `json:"openNow"`
	// MapOnly returns only shops with valid coordinates (map view, FR-2.5).
	MapOnly bool `json:"mapOnly"`
	Page    int  `json:"page"`
	Size    int  `json:"pageSize"`
}

func (s *Service) SearchShops(ctx context.Context, viewer *Actor, in ShopSearchInput) (*Page[ShopView], error) {
	q := bson.M{"status": domain.ShopActive}
	if in.Q != "" {
		q["name"] = bson.M{"$regex": regexEscape(in.Q), "$options": "i"}
	}
	if in.City != "" {
		q["city"] = bson.M{"$regex": "^" + regexEscape(in.City) + "$", "$options": "i"}
	}
	if in.MapOnly {
		q["location"] = bson.M{"$exists": true}
	}
	all, err := s.r.Shops.List(ctx, q, datastore.FindOpts{Sort: []datastore.SortField{desc("ratingAvg"), asc("name")}, Limit: 1000})
	if err != nil {
		return nil, err
	}
	var origin *domain.GeoPoint
	if in.Lat != nil && in.Lng != nil {
		origin = &domain.GeoPoint{Lat: *in.Lat, Lng: *in.Lng}
	}
	type sd struct {
		v ShopView
		d float64
	}
	var kept []sd
	for i := range all {
		sh := &all[i]
		v := s.shopView(sh, viewer)
		if in.OpenNow && !v.OpenNow {
			continue
		}
		d := math.MaxFloat64
		if origin != nil {
			if sh.Location == nil {
				if in.RadiusKm > 0 {
					continue
				}
			} else {
				d = s.Maps.DistanceKm(*origin, *sh.Location)
				if in.RadiusKm > 0 && d > in.RadiusKm {
					continue
				}
				r := math.Round(d*10) / 10
				v.DistanceKm = &r
			}
		}
		kept = append(kept, sd{v, d})
	}
	if origin != nil {
		sort.SliceStable(kept, func(i, j int) bool { return kept[i].d < kept[j].d })
	}
	pg := repository.NewPaging(in.Page, in.Size)
	if in.MapOnly && in.Size == 0 {
		pg.Size = 100
	}
	start := min((pg.Page-1)*pg.Size, len(kept))
	end := min(start+pg.Size, len(kept))
	out := &Page[ShopView]{Total: int64(len(kept)), Page: pg.Page, PageSize: pg.Size, Items: []ShopView{}}
	for _, k := range kept[start:end] {
		out.Items = append(out.Items, k.v)
	}
	return out, nil
}

// Recommendations (FR-2.9) score buyable products by popularity and rating, boosted by
// what the customer bought, viewed, favourited and prefers. Exact weights are TBD
// (US-B25); new accounts get the popularity/rating ranking.
func (s *Service) Recommendations(ctx context.Context, viewer *Actor, limit int) ([]ProductView, error) {
	if limit <= 0 || limit > 50 {
		limit = 12
	}
	cands, err := s.r.Products.List(ctx, buyableFilter(), datastore.FindOpts{Sort: []datastore.SortField{desc("soldCount"), desc("ratingAvg")}, Limit: 500})
	if err != nil {
		return nil, err
	}
	interest := map[string]float64{} // "cat:x", "flower:y", "occasion:z", "shop:s"
	seen := map[string]bool{}
	bump := func(p *domain.Product, w float64) {
		interest["cat:"+p.CategoryID] += w
		interest["shop:"+p.ShopID] += w / 2
		for _, f := range p.FlowerTypes {
			interest["flower:"+f] += w
		}
		for _, o := range p.Occasions {
			interest["occasion:"+o] += w
		}
	}
	if viewer != nil && viewer.CanShop() {
		u, err := s.r.Users.Get(ctx, viewer.UserID)
		if err == nil {
			for _, f := range u.Preferences.Flowers {
				interest["flower:"+f] += 2
			}
			for _, o := range u.Preferences.Occasions {
				interest["occasion:"+o] += 2
			}
			for _, id := range u.RecentViews {
				if p, err := s.r.Products.Get(ctx, id); err == nil {
					bump(p, 1)
					seen[id] = true
				}
			}
		}
		if fav, err := s.r.Favorites.FindOne(ctx, bson.M{"customerId": viewer.UserID}); err == nil {
			for _, id := range fav.ProductIDs {
				if p, err := s.r.Products.Get(ctx, id); err == nil {
					bump(p, 2)
				}
			}
		}
		subs, _ := s.r.Suborders.List(ctx, bson.M{"customerId": viewer.UserID, "status": bson.M{"$ne": domain.SubCancelled}}, datastore.FindOpts{Sort: []datastore.SortField{desc("createdAt")}, Limit: 30})
		for _, so := range subs {
			for _, it := range so.Items {
				if p, err := s.r.Products.Get(ctx, it.ProductID); err == nil {
					bump(p, 3)
				}
			}
		}
	}
	type scored struct {
		p     domain.Product
		score float64
	}
	var list []scored
	for _, p := range cands {
		if viewer != nil && p.OwnerID == viewer.UserID {
			continue // never recommend the florist's own products
		}
		sc := math.Log1p(float64(p.SoldCount))*1.5 + p.RatingAvg*0.8 + math.Log1p(float64(p.ViewCount))*0.3
		sc += interest["cat:"+p.CategoryID] + interest["shop:"+p.ShopID]
		for _, f := range p.FlowerTypes {
			sc += interest["flower:"+f] * 0.7
		}
		for _, o := range p.Occasions {
			sc += interest["occasion:"+o] * 0.7
		}
		if seen[p.ID] {
			sc *= 0.6 // prefer something new over what was just viewed
		}
		list = append(list, scored{p, sc})
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].score > list[j].score })
	favs := s.favoriteSet(ctx, viewer)
	out := []ProductView{}
	for _, x := range list {
		if len(out) == limit {
			break
		}
		v := s.productView(&x.p, viewer)
		v.IsFavorite = favs[v.ID]
		out = append(out, v)
	}
	return out, nil
}

// ---------- FX (FR-2.8) ----------

type FXView struct {
	Base           string             `json:"base"`
	ChargeCurrency string             `json:"chargeCurrency"` // what the customer is actually charged in
	Rates          map[string]float64 `json:"rates"`
	AsOf           string             `json:"asOf"`
	Provider       string             `json:"provider"`
}

func (s *Service) Rates(ctx context.Context) (*FXView, error) {
	r, at, err := s.FX.Rates(ctx, s.Cfg.BaseCurrency)
	if err != nil {
		return nil, err
	}
	return &FXView{Base: s.Cfg.BaseCurrency, ChargeCurrency: s.Cfg.BaseCurrency, Rates: r, AsOf: at.Format("2006-01-02"), Provider: s.FX.Name()}, nil
}

// lowerAll is used by tests/seed.
func lowerAll(v []string) []string {
	out := make([]string, len(v))
	for i, x := range v {
		out[i] = strings.ToLower(x)
	}
	return out
}
