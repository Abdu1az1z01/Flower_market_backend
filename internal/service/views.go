package service

import (
	"time"

	"github.com/Abdu1az1z01/flower_market_backend/internal/datastore"
	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
)

// API views (JSON). Internal fields such as password hashes, TOTP secrets or token
// versions never leave the service layer.

var dsNone = datastore.FindOpts{}

func asc(f string) datastore.SortField  { return datastore.SortField{Field: f} }
func desc(f string) datastore.SortField { return datastore.SortField{Field: f, Desc: true} }

type Page[T any] struct {
	Items    []T   `json:"items"`
	Total    int64 `json:"total"`
	Page     int   `json:"page"`
	PageSize int   `json:"pageSize"`
}

type UserView struct {
	ID          string             `json:"id"`
	Email       string             `json:"email"`
	Phone       string             `json:"phone,omitempty"`
	FirstName   string             `json:"firstName"`
	LastName    string             `json:"lastName"`
	PhotoURL    string             `json:"photoUrl,omitempty"`
	BirthDate   string             `json:"birthDate,omitempty"` // YYYY-MM-DD
	Roles       []string           `json:"roles"`
	Status      string             `json:"status"`
	ShopID      string             `json:"shopId,omitempty"`
	Addresses   []domain.Address   `json:"addresses"`
	Preferences domain.Preferences `json:"preferences"`
	// IsSeller: Profile shows "Seller Dashboard" instead of "Become a Seller" (FR-2.6).
	IsSeller    bool      `json:"isSeller"`
	Permissions []string  `json:"permissions,omitempty"` // admins only
	CreatedAt   time.Time `json:"createdAt"`
}

func (s *Service) userView(u *domain.User) UserView {
	v := UserView{ID: u.ID, Email: u.Email, Phone: u.Phone, FirstName: u.FirstName, LastName: u.LastName,
		Roles: u.Roles, Status: u.Status, ShopID: u.ShopID, Addresses: u.Addresses, Preferences: u.Preferences,
		IsSeller: u.HasRole(domain.RoleFlorist) && u.ShopID != "", CreatedAt: u.CreatedAt}
	if v.Addresses == nil {
		v.Addresses = []domain.Address{}
	}
	if u.PhotoKey != "" {
		v.PhotoURL = s.publicURL(u.PhotoKey)
	}
	if u.BirthDate != nil {
		v.BirthDate = u.BirthDate.Format("2006-01-02")
	}
	return v
}

type ShopView struct {
	ID           string                `json:"id"`
	OwnerID      string                `json:"ownerId"`
	Name         string                `json:"name"`
	Description  string                `json:"description"`
	Address      string                `json:"address"`
	City         string                `json:"city"`
	Phone        string                `json:"phone"`
	LogoURL      string                `json:"logoUrl,omitempty"`
	Photos       []FileRef             `json:"photos"`
	OpeningHours []domain.OpeningHours `json:"openingHours"`
	TimeZone     string                `json:"timeZone"`
	Location     *domain.GeoPoint      `json:"location,omitempty"`
	RouteURL     string                `json:"routeUrl,omitempty"`
	Status       string                `json:"status"`
	StatusReason string                `json:"statusReason,omitempty"`
	RatingAvg    float64               `json:"ratingAvg"`
	RatingCount  int                   `json:"ratingCount"`
	DistanceKm   *float64              `json:"distanceKm,omitempty"`
	IsOwn        bool                  `json:"isOwn"`
	OpenNow      bool                  `json:"openNow"`
	CreatedAt    time.Time             `json:"createdAt"`
}

type FileRef struct {
	Key string `json:"key"`
	URL string `json:"url"`
}

func (s *Service) shopView(sh *domain.Shop, viewer *Actor) ShopView {
	v := ShopView{ID: sh.ID, OwnerID: sh.OwnerID, Name: sh.Name, Description: sh.Description, Address: sh.Address, City: sh.City,
		Phone: sh.Phone, OpeningHours: sh.OpeningHours, TimeZone: sh.TimeZone, Location: sh.Location, Status: sh.Status,
		RatingAvg: sh.RatingAvg, RatingCount: sh.RatingCount, CreatedAt: sh.CreatedAt, Photos: []FileRef{}}
	if sh.LogoKey != "" {
		v.LogoURL = s.publicURL(sh.LogoKey)
	}
	for _, k := range sh.PhotoKeys {
		v.Photos = append(v.Photos, FileRef{Key: k, URL: s.publicURL(k)})
	}
	if sh.Location != nil {
		v.RouteURL = s.Maps.RouteURL(*sh.Location)
	}
	if viewer != nil && viewer.UserID == sh.OwnerID {
		v.IsOwn = true
		v.StatusReason = sh.StatusReason
	}
	v.OpenNow = s.openAt(sh, s.now())
	if v.OpeningHours == nil {
		v.OpeningHours = []domain.OpeningHours{}
	}
	return v
}

type VariantView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Size        string `json:"size"`
	Price       int64  `json:"price"`      // original
	FinalPrice  int64  `json:"finalPrice"` // after discount
	StockStatus string `json:"stockStatus"`
	InStock     bool   `json:"inStock"`
}

type ProductView struct {
	ID               string        `json:"id"`
	ShopID           string        `json:"shopId"`
	ShopName         string        `json:"shopName"`
	Name             string        `json:"name"`
	Description      string        `json:"description"`
	CategoryID       string        `json:"categoryId"`
	Images           []FileRef     `json:"images"`
	FlowerTypes      []string      `json:"flowerTypes"`
	Colors           []string      `json:"colors"`
	Composition      string        `json:"composition"`
	Occasions        []string      `json:"occasions"`
	PrepTimeMinutes  int           `json:"prepTimeMinutes"`
	DiscountPercent  int           `json:"discountPercent"`
	Variants         []VariantView `json:"variants"`
	MinPrice         int64         `json:"minPrice"`
	Currency         string        `json:"currency"`
	RatingAvg        float64       `json:"ratingAvg"`
	RatingCount      int           `json:"ratingCount"`
	SoldCount        int           `json:"soldCount"`
	Status           string        `json:"status"`
	Moderated        bool          `json:"moderated"`
	ModerationReason string        `json:"moderationReason,omitempty"`
	// Buyable is false when hidden, moderated, the shop is not active, or every variant is out of stock.
	Buyable bool `json:"buyable"`
	// IsOwn: the viewer owns this product → "own product" state, no Add to cart (US-B29).
	IsOwn      bool      `json:"isOwn"`
	IsFavorite bool      `json:"isFavorite"`
	DistanceKm *float64  `json:"distanceKm,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

func (s *Service) productView(p *domain.Product, viewer *Actor) ProductView {
	v := ProductView{ID: p.ID, ShopID: p.ShopID, ShopName: p.ShopName, Name: p.Name, Description: p.Description, CategoryID: p.CategoryID,
		FlowerTypes: p.FlowerTypes, Colors: p.Colors, Composition: p.Composition, Occasions: p.Occasions, PrepTimeMinutes: p.PrepTimeMinutes,
		DiscountPercent: p.DiscountPercent, MinPrice: p.MinPrice, Currency: s.Cfg.BaseCurrency, RatingAvg: p.RatingAvg, RatingCount: p.RatingCount,
		SoldCount: p.SoldCount, Status: p.Status, Moderated: p.Moderated, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt, Images: []FileRef{}}
	for _, k := range p.ImageKeys {
		v.Images = append(v.Images, FileRef{Key: k, URL: s.publicURL(k)})
	}
	anyIn := false
	for _, vr := range p.Variants {
		in := vr.StockStatus == domain.StockIn
		anyIn = anyIn || in
		v.Variants = append(v.Variants, VariantView{ID: vr.ID, Name: vr.Name, Size: vr.Size, Price: vr.Price,
			FinalPrice: domain.EffectivePrice(vr.Price, p.DiscountPercent), StockStatus: vr.StockStatus, InStock: in})
	}
	if v.Variants == nil {
		v.Variants = []VariantView{}
	}
	v.Buyable = p.Buyable() && anyIn
	if viewer != nil && viewer.UserID == p.OwnerID {
		v.IsOwn = true
		v.Buyable = false
		v.ModerationReason = p.ModerationReason
	}
	for _, f := range []*[]string{&v.FlowerTypes, &v.Colors, &v.Occasions} {
		if *f == nil {
			*f = []string{}
		}
	}
	return v
}

type CategoryView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	NameRU      string `json:"nameRu,omitempty"`
	Description string `json:"description"`
	Active      bool   `json:"active"`
}

func categoryView(c *domain.Category) CategoryView {
	return CategoryView{ID: c.ID, Name: c.Name, NameRU: c.NameRU, Description: c.Description, Active: c.Active}
}
