package service

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Abdu1az1z01/flower_market_backend/internal/datastore"
	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/repository"
)

// ---------- Shop management (FR-3.9–3.11, US-S1, US-S10) ----------

// openAt reports whether a shop is open at t in its own time zone.
func (s *Service) openAt(sh *domain.Shop, t time.Time) bool {
	loc, err := time.LoadLocation(sh.TimeZone)
	if err != nil {
		loc = time.UTC
	}
	lt := t.In(loc)
	hm := lt.Format("15:04")
	for _, h := range sh.OpeningHours {
		if h.Day == int(lt.Weekday()) && !h.Closed {
			return hm >= h.Open && hm < h.Close
		}
	}
	return false
}

func (s *Service) GetShop(ctx context.Context, viewer *Actor, id string) (*ShopView, error) {
	sh, err := s.r.Shops.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if sh.Status != domain.ShopActive && (viewer == nil || viewer.UserID != sh.OwnerID) && !viewer.IsAdmin() {
		return nil, domain.ErrNotFound
	}
	v := s.shopView(sh, viewer)
	return &v, nil
}

func (s *Service) MyShop(ctx context.Context, a *Actor) (*ShopView, error) {
	if err := requireFlorist(a); err != nil {
		return nil, err
	}
	sh, err := s.r.Shops.Get(ctx, a.ShopID)
	if err != nil {
		return nil, err
	}
	v := s.shopView(sh, a)
	return &v, nil
}

type ShopUpdateInput struct {
	Name         *string               `json:"name"`
	Description  *string               `json:"description"`
	Address      *string               `json:"address"`
	City         *string               `json:"city"`
	Phone        *string               `json:"phone"`
	Location     *domain.GeoPoint      `json:"location"`
	OpeningHours []domain.OpeningHours `json:"openingHours"`
	TimeZone     *string               `json:"timeZone"`
	LogoFileID   *string               `json:"logoFileId"`
	// PhotoFileIDs replaces the gallery: new uploads by id, existing photos by key.
	Photos []string `json:"photos"`
}

// UpdateMyShop changes only the caller's own shop; the shop id comes from the
// database, never from the request (ownership check, US-S1 #3).
func (s *Service) UpdateMyShop(ctx context.Context, a *Actor, in ShopUpdateInput) (*ShopView, error) {
	if err := requireFlorist(a); err != nil {
		return nil, err
	}
	sh, err := s.r.Shops.Get(ctx, a.ShopID)
	if err != nil {
		return nil, err
	}
	if sh.OwnerID != a.UserID {
		return nil, domain.ErrForbidden
	}
	fe := fieldErrs{}
	set := bson.M{"updatedAt": s.now()}
	if in.Name != nil {
		if v := clean(*in.Name, 80); v == "" {
			fe.add("name", "required")
		} else {
			set["name"] = v
		}
	}
	if in.Description != nil {
		set["description"] = clean(*in.Description, 1000)
	}
	if in.Address != nil {
		if v := clean(*in.Address, 200); v == "" {
			fe.add("address", "required")
		} else {
			set["address"] = v
		}
	}
	if in.City != nil {
		if v := clean(*in.City, 80); v == "" {
			fe.add("city", "required")
		} else {
			set["city"] = v
		}
	}
	if in.Phone != nil {
		if p := normPhone(*in.Phone); !validPhone(p) {
			fe.add("phone", "invalid_phone")
		} else {
			set["phone"] = p
		}
	}
	if in.Location != nil {
		if !validLocation(in.Location) {
			fe.add("location", "invalid_coordinates")
		} else {
			set["location"] = in.Location
		}
	}
	if in.OpeningHours != nil {
		if h := validateHours(in.OpeningHours, fe); h != nil {
			set["openingHours"] = h
		}
	}
	if in.TimeZone != nil {
		if _, err := time.LoadLocation(*in.TimeZone); err != nil {
			fe.add("timeZone", "invalid")
		} else {
			set["timeZone"] = *in.TimeZone
		}
	}
	if in.LogoFileID != nil {
		if *in.LogoFileID == "" {
			set["logoKey"] = ""
		} else {
			f, err := s.ownedFiles(ctx, a, []string{*in.LogoFileID}, domain.FileShopImage)
			if err != nil {
				return nil, err
			}
			set["logoKey"] = f[0].Key
		}
	}
	if in.Photos != nil {
		keys, err := s.resolveImages(ctx, a, in.Photos, sh.PhotoKeys, domain.FileShopImage, 0, 10)
		if err != nil {
			return nil, err
		}
		set["photoKeys"] = keys
	}
	if err := fe.err(); err != nil {
		return nil, err
	}
	if err := s.r.Shops.Update(ctx, sh.ID, bson.M{"$set": set}); err != nil {
		return nil, err
	}
	// keep the denormalized copy in products in sync (search & listing)
	pset := bson.M{}
	if v, ok := set["name"]; ok {
		pset["shopName"] = v
	}
	if v, ok := set["location"]; ok {
		pset["shopLoc"] = v
	}
	if len(pset) > 0 {
		_, _ = s.r.Products.UpdateMany(ctx, bson.M{"shopId": sh.ID}, bson.M{"$set": pset})
	}
	return s.MyShop(ctx, a)
}

// resolveImages turns a list of "existing key or new file id" into ordered storage keys.
func (s *Service) resolveImages(ctx context.Context, a *Actor, refs, existing []string, kind string, minN, maxN int) ([]string, error) {
	if len(refs) < minN || len(refs) > maxN {
		return nil, domain.Validation(map[string]string{"images": "count_out_of_range"})
	}
	out := make([]string, 0, len(refs))
	seen := map[string]bool{}
	for _, r := range refs {
		if contains(existing, r) {
			if !seen[r] {
				out = append(out, r)
				seen[r] = true
			}
			continue
		}
		f, err := s.ownedFiles(ctx, a, []string{r}, kind)
		if err != nil {
			return nil, err
		}
		if !seen[f[0].Key] {
			out = append(out, f[0].Key)
			seen[f[0].Key] = true
		}
	}
	if len(out) < minN {
		return nil, domain.Validation(map[string]string{"images": "count_out_of_range"})
	}
	return out, nil
}

// ---------- categories (FR-3.7) ----------

func (s *Service) Categories(ctx context.Context, includeInactive bool) ([]CategoryView, error) {
	f := bson.M{"active": true}
	if includeInactive {
		f = bson.M{}
	}
	list, err := s.r.Categories.List(ctx, f, datastore.FindOpts{Sort: []datastore.SortField{asc("name")}})
	if err != nil {
		return nil, err
	}
	out := make([]CategoryView, len(list))
	for i := range list {
		out[i] = categoryView(&list[i])
	}
	return out, nil
}

// ---------- products (FR-3.1–3.8, US-S2, US-S3, US-S9) ----------

type VariantInput struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Size        string `json:"size"`
	Price       int64  `json:"price"`
	StockStatus string `json:"stockStatus"`
}

type ProductInput struct {
	Name            string         `json:"name"`
	Description     string         `json:"description"`
	CategoryID      string         `json:"categoryId"`
	Images          []string       `json:"images"` // new upload ids or existing keys, in display order
	FlowerTypes     []string       `json:"flowerTypes"`
	Colors          []string       `json:"colors"`
	Composition     string         `json:"composition"`
	Occasions       []string       `json:"occasions"`
	PrepTimeMinutes int            `json:"prepTimeMinutes"`
	DiscountPercent int            `json:"discountPercent"`
	Variants        []VariantInput `json:"variants"`
	Published       *bool          `json:"published"`
}

func (s *Service) validateProduct(ctx context.Context, in *ProductInput, fe fieldErrs) []domain.Variant {
	in.Name = clean(in.Name, 120)
	in.Description = clean(in.Description, 3000)
	in.Composition = clean(in.Composition, 1000)
	if in.Name == "" {
		fe.add("name", "required")
	}
	if in.Description == "" {
		fe.add("description", "required")
	}
	if c, err := s.r.Categories.Get(ctx, in.CategoryID); err != nil || !c.Active {
		fe.add("categoryId", "unknown_category") // florists choose an existing category only
	}
	in.FlowerTypes = cleanList(in.FlowerTypes, 15, 40)
	in.Colors = cleanList(in.Colors, 10, 30)
	in.Occasions = cleanList(in.Occasions, 10, 40)
	if len(in.FlowerTypes) == 0 {
		fe.add("flowerTypes", "required")
	}
	if in.PrepTimeMinutes < 0 || in.PrepTimeMinutes > 7*24*60 {
		fe.add("prepTimeMinutes", "out_of_range")
	}
	if in.DiscountPercent < 0 || in.DiscountPercent > 90 {
		fe.add("discountPercent", "out_of_range")
	}
	if len(in.Variants) == 0 || len(in.Variants) > 10 {
		fe.add("variants", "count_out_of_range")
	}
	out := []domain.Variant{}
	names := map[string]bool{}
	for _, v := range in.Variants {
		name := clean(v.Name, 30)
		if name == "" || names[name] {
			fe.add("variants", "invalid_name")
			continue
		}
		names[name] = true
		if v.Price <= 0 || v.Price > 100_000_00 {
			fe.add("variants", "invalid_price")
			continue
		}
		st := v.StockStatus
		if st != domain.StockOut {
			st = domain.StockIn
		}
		id := v.ID
		if id == "" {
			id = repository.NewID()
		}
		out = append(out, domain.Variant{ID: id, Name: name, Size: clean(v.Size, 80), Price: v.Price, StockStatus: st})
	}
	return out
}

func minPrice(vs []domain.Variant, discount int) int64 {
	var m int64
	for _, v := range vs {
		p := domain.EffectivePrice(v.Price, discount)
		if m == 0 || p < m {
			m = p
		}
	}
	return m
}

func (s *Service) activeShopFor(ctx context.Context, a *Actor) (*domain.Shop, error) {
	if err := requireFlorist(a); err != nil {
		return nil, err
	}
	sh, err := s.r.Shops.Get(ctx, a.ShopID)
	if err != nil {
		return nil, err
	}
	if sh.OwnerID != a.UserID {
		return nil, domain.ErrForbidden
	}
	return sh, nil
}

// CreateProduct publishes immediately — no approval queue (FR-3.8) — when the shop is active.
func (s *Service) CreateProduct(ctx context.Context, a *Actor, in ProductInput) (*ProductView, error) {
	sh, err := s.activeShopFor(ctx, a)
	if err != nil {
		return nil, err
	}
	if sh.Status != domain.ShopActive {
		return nil, domain.ErrShopNotActive
	}
	fe := fieldErrs{}
	variants := s.validateProduct(ctx, &in, fe)
	keys, ierr := s.resolveImages(ctx, a, in.Images, nil, domain.FileProductImage, 1, 10) // FR-3.4: 1–10 images
	if ierr != nil {
		fe.add("images", "count_out_of_range")
	}
	if err := fe.err(); err != nil {
		return nil, err
	}
	status := domain.ProductPublished
	if in.Published != nil && !*in.Published {
		status = domain.ProductHidden
	}
	now := s.now()
	p := domain.Product{ID: repository.NewID(), ShopID: sh.ID, OwnerID: sh.OwnerID, Name: in.Name, Description: in.Description, CategoryID: in.CategoryID,
		ImageKeys: keys, FlowerTypes: in.FlowerTypes, Colors: in.Colors, Composition: in.Composition, Occasions: in.Occasions,
		PrepTimeMinutes: in.PrepTimeMinutes, DiscountPercent: in.DiscountPercent, Variants: variants, Status: status,
		ShopStatus: sh.Status, ShopName: sh.Name, ShopLoc: sh.Location, MinPrice: minPrice(variants, in.DiscountPercent), CreatedAt: now, UpdatedAt: now}
	if err := s.r.Products.Insert(ctx, &p); err != nil {
		return nil, err
	}
	v := s.productView(&p, a)
	return &v, nil
}

func (s *Service) ownProduct(ctx context.Context, a *Actor, id string) (*domain.Product, error) {
	if err := requireFlorist(a); err != nil {
		return nil, err
	}
	p, err := s.r.Products.Get(ctx, id)
	if err != nil || p.Status == domain.ProductDeleted {
		return nil, domain.ErrNotFound
	}
	if p.ShopID != a.ShopID || p.OwnerID != a.UserID {
		return nil, domain.ErrForbidden // other florists' products can't be edited
	}
	return p, nil
}

// UpdateProduct replaces the editable fields. Orders keep their own snapshots (SAD §5.3).
func (s *Service) UpdateProduct(ctx context.Context, a *Actor, id string, in ProductInput) (*ProductView, error) {
	p, err := s.ownProduct(ctx, a, id)
	if err != nil {
		return nil, err
	}
	sh, err := s.r.Shops.Get(ctx, p.ShopID)
	if err != nil {
		return nil, err
	}
	if sh.Status != domain.ShopActive {
		return nil, domain.ErrShopNotActive
	}
	fe := fieldErrs{}
	variants := s.validateProduct(ctx, &in, fe)
	keys, ierr := s.resolveImages(ctx, a, in.Images, p.ImageKeys, domain.FileProductImage, 1, 10)
	if ierr != nil {
		fe.add("images", "count_out_of_range")
	}
	if err := fe.err(); err != nil {
		return nil, err
	}
	status := p.Status
	if in.Published != nil {
		status = domain.ProductHidden
		if *in.Published {
			status = domain.ProductPublished
		}
	}
	set := bson.M{"name": in.Name, "description": in.Description, "categoryId": in.CategoryID, "imageKeys": keys, "flowerTypes": in.FlowerTypes,
		"colors": in.Colors, "composition": in.Composition, "occasions": in.Occasions, "prepTimeMinutes": in.PrepTimeMinutes,
		"discountPercent": in.DiscountPercent, "variants": variants, "status": status, "minPrice": minPrice(variants, in.DiscountPercent), "updatedAt": s.now()}
	if err := s.r.Products.Update(ctx, p.ID, bson.M{"$set": set}); err != nil {
		return nil, err
	}
	return s.sellerProduct(ctx, a, p.ID)
}

func (s *Service) sellerProduct(ctx context.Context, a *Actor, id string) (*ProductView, error) {
	p, err := s.ownProduct(ctx, a, id)
	if err != nil {
		return nil, err
	}
	v := s.productView(p, a)
	return &v, nil
}

func (s *Service) SellerProduct(ctx context.Context, a *Actor, id string) (*ProductView, error) {
	return s.sellerProduct(ctx, a, id)
}

// SetProductVisibility hides or shows a product (US-S3).
func (s *Service) SetProductVisibility(ctx context.Context, a *Actor, id string, published bool) (*ProductView, error) {
	p, err := s.ownProduct(ctx, a, id)
	if err != nil {
		return nil, err
	}
	st := domain.ProductHidden
	if published {
		st = domain.ProductPublished
	}
	if err := s.r.Products.Update(ctx, p.ID, bson.M{"$set": bson.M{"status": st, "updatedAt": s.now()}}); err != nil {
		return nil, err
	}
	return s.sellerProduct(ctx, a, id)
}

// SetVariantStock is the manual In Stock / Out of Stock switch (FR-3.3, FR-3.5).
func (s *Service) SetVariantStock(ctx context.Context, a *Actor, id, variantID, stock string) (*ProductView, error) {
	p, err := s.ownProduct(ctx, a, id)
	if err != nil {
		return nil, err
	}
	if stock != domain.StockIn && stock != domain.StockOut {
		return nil, domain.Validation(map[string]string{"stockStatus": "invalid"})
	}
	found := false
	for i := range p.Variants {
		if p.Variants[i].ID == variantID {
			p.Variants[i].StockStatus = stock
			found = true
		}
	}
	if !found {
		return nil, domain.ErrNotFound
	}
	if err := s.r.Products.Update(ctx, p.ID, bson.M{"$set": bson.M{"variants": p.Variants, "updatedAt": s.now()}}); err != nil {
		return nil, err
	}
	return s.sellerProduct(ctx, a, id)
}

// DeleteProduct removes the product from the marketplace; history stays intact.
func (s *Service) DeleteProduct(ctx context.Context, a *Actor, id string) error {
	p, err := s.ownProduct(ctx, a, id)
	if err != nil {
		return err
	}
	if err := s.r.Products.Update(ctx, p.ID, bson.M{"$set": bson.M{"status": domain.ProductDeleted, "updatedAt": s.now()}}); err != nil {
		return err
	}
	_, _ = s.r.Favorites.UpdateMany(ctx, bson.M{"productIds": p.ID}, bson.M{"$pull": bson.M{"productIds": p.ID}})
	return nil
}

type SellerProductFilter struct {
	Status string `json:"status"` // published | hidden | out_of_stock | moderated
	Q      string `json:"q"`
	Page   int    `json:"page"`
	Size   int    `json:"pageSize"`
}

func (s *Service) SellerProducts(ctx context.Context, a *Actor, f SellerProductFilter) (*Page[ProductView], error) {
	if err := requireFlorist(a); err != nil {
		return nil, err
	}
	q := bson.M{"shopId": a.ShopID, "status": bson.M{"$ne": domain.ProductDeleted}}
	switch f.Status {
	case domain.ProductPublished, domain.ProductHidden:
		q["status"] = f.Status
	case "out_of_stock":
		q["variants"] = bson.M{"$elemMatch": bson.M{"stockStatus": domain.StockOut}}
	case "moderated":
		q["moderated"] = true
	}
	if f.Q != "" {
		q["name"] = bson.M{"$regex": regexEscape(f.Q), "$options": "i"}
	}
	pg := repository.NewPaging(f.Page, f.Size)
	items, total, err := s.r.Products.Page(ctx, q, []datastore.SortField{desc("updatedAt"), asc("_id")}, pg)
	if err != nil {
		return nil, err
	}
	out := &Page[ProductView]{Total: total, Page: pg.Page, PageSize: pg.Size, Items: make([]ProductView, len(items))}
	for i := range items {
		out.Items[i] = s.productView(&items[i], a)
	}
	return out, nil
}

// GetProduct is the public product page. The viewer's own products show the "own
// product" state (UI "Product · own product") and aren't buyable.
func (s *Service) GetProduct(ctx context.Context, viewer *Actor, id string) (*ProductView, error) {
	p, err := s.r.Products.Get(ctx, id)
	if err != nil || p.Status == domain.ProductDeleted {
		return nil, domain.ErrNotFound
	}
	own := viewer != nil && viewer.UserID == p.OwnerID
	if !own && !viewer.IsAdmin() && (p.Status != domain.ProductPublished || p.Moderated || p.ShopStatus != domain.ShopActive) {
		return nil, domain.ErrNotFound
	}
	v := s.productView(p, viewer)
	if !own {
		_ = s.r.Products.Update(ctx, p.ID, bson.M{"$inc": bson.M{"viewCount": 1}})
		if viewer != nil && viewer.CanShop() {
			// recently viewed, newest last, capped at 30 (recommendations, FR-2.9)
			_ = s.r.Users.Update(ctx, viewer.UserID, bson.M{"$pull": bson.M{"recentViews": p.ID}})
			_ = s.r.Users.Update(ctx, viewer.UserID, bson.M{"$push": bson.M{"recentViews": bson.M{"$each": bson.A{p.ID}, "$slice": -30}}})
		}
	}
	if viewer != nil && viewer.CanShop() {
		if fav, err := s.r.Favorites.FindOne(ctx, bson.M{"customerId": viewer.UserID}); err == nil {
			v.IsFavorite = contains(fav.ProductIDs, p.ID)
		}
	}
	return &v, nil
}

// syncShopToProducts copies shop status/name/location into its products after a change.
func (s *Service) syncShopToProducts(ctx context.Context, sh *domain.Shop) {
	_, _ = s.r.Products.UpdateMany(ctx, bson.M{"shopId": sh.ID}, bson.M{"$set": bson.M{"shopStatus": sh.Status, "shopName": sh.Name, "shopLoc": sh.Location}})
}
