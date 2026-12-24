package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/repository"
)

// ---------- Cart & favorites (FR-2.2, FR-2.4, FR-4.1, US-B3, US-B29) ----------

type CartItemInput struct {
	ProductID string `json:"productId"`
	VariantID string `json:"variantId"`
	Quantity  int    `json:"quantity"`
}

// Problems flagged on cart lines; such lines must be removed before checkout.
const (
	IssueOwnShop     = "own_shop"
	IssueUnavailable = "unavailable"
	IssueOutOfStock  = "out_of_stock"
)

type CartLine struct {
	ID              string `json:"id"`
	ProductID       string `json:"productId"`
	VariantID       string `json:"variantId"`
	ShopID          string `json:"shopId"`
	ProductName     string `json:"productName"`
	VariantName     string `json:"variantName"`
	Size            string `json:"size"`
	ImageURL        string `json:"imageUrl,omitempty"`
	Quantity        int    `json:"quantity"`
	UnitPrice       int64  `json:"unitPrice"`
	DiscountPercent int    `json:"discountPercent"`
	FinalUnitPrice  int64  `json:"finalUnitPrice"`
	LineTotal       int64  `json:"lineTotal"`
	Issue           string `json:"issue,omitempty"`
}

type CartShopGroup struct {
	ShopID   string     `json:"shopId"`
	ShopName string     `json:"shopName"`
	Lines    []CartLine `json:"lines"`
	Subtotal int64      `json:"subtotal"`
}

type CartView struct {
	Shops     []CartShopGroup `json:"shops"`
	ItemCount int             `json:"itemCount"`
	Subtotal  int64           `json:"subtotal"`
	Currency  string          `json:"currency"`
	// HasIssues blocks checkout until flagged lines are removed (FR-4.1).
	HasIssues bool `json:"hasIssues"`
}

const maxQty = 20

func (s *Service) loadCart(ctx context.Context, userID string) (*domain.Cart, error) {
	c, err := s.r.Carts.FindOne(ctx, bson.M{"customerId": userID})
	if err == domain.ErrNotFound {
		return &domain.Cart{ID: repository.NewID(), CustomerID: userID, Items: []domain.CartItem{}}, nil
	}
	return c, err
}

func (s *Service) saveCart(ctx context.Context, c *domain.Cart) error {
	return s.r.Carts.Upsert(ctx, bson.M{"customerId": c.CustomerID}, bson.M{"$set": bson.M{"items": c.Items, "updatedAt": s.now()}, "$setOnInsert": bson.M{"_id": c.ID}})
}

// checkItem validates one line for this buyer: product exists and is buyable, the
// variant is in stock and the product isn't from the buyer's own shop.
func (s *Service) checkItem(ctx context.Context, a *Actor, productID, variantID string) (*domain.Product, *domain.Variant, error) {
	p, err := s.r.Products.Get(ctx, productID)
	if err != nil || p.Status == domain.ProductDeleted {
		return nil, nil, domain.ErrNotBuyable
	}
	if p.OwnerID == a.UserID || (a.ShopID != "" && p.ShopID == a.ShopID) {
		return p, nil, domain.ErrOwnShop
	}
	if !p.Buyable() {
		return p, nil, domain.ErrNotBuyable
	}
	v := p.Variant(variantID)
	if v == nil {
		return p, nil, domain.ErrNotBuyable
	}
	if v.StockStatus != domain.StockIn {
		return p, v, domain.ErrOutOfStock
	}
	return p, v, nil
}

func (s *Service) Cart(ctx context.Context, a *Actor) (*CartView, error) {
	if err := requireShopper(a); err != nil {
		return nil, err
	}
	c, err := s.loadCart(ctx, a.UserID)
	if err != nil {
		return nil, err
	}
	return s.cartView(ctx, a, c), nil
}

func (s *Service) cartView(ctx context.Context, a *Actor, c *domain.Cart) *CartView {
	v := &CartView{Shops: []CartShopGroup{}, Currency: s.Cfg.BaseCurrency}
	idx := map[string]int{}
	for _, it := range c.Items {
		line := CartLine{ID: it.ID, ProductID: it.ProductID, VariantID: it.VariantID, ShopID: it.ShopID, Quantity: it.Quantity}
		p, vr, err := s.checkItem(ctx, a, it.ProductID, it.VariantID)
		shopName := ""
		if p != nil {
			line.ProductName, shopName, line.DiscountPercent = p.Name, p.ShopName, p.DiscountPercent
			if len(p.ImageKeys) > 0 {
				line.ImageURL = s.publicURL(p.ImageKeys[0])
			}
			if vr == nil {
				vr = p.Variant(it.VariantID)
			}
		}
		if vr != nil {
			line.VariantName, line.Size, line.UnitPrice = vr.Name, vr.Size, vr.Price
			line.FinalUnitPrice = domain.EffectivePrice(vr.Price, line.DiscountPercent)
			line.LineTotal = line.FinalUnitPrice * int64(it.Quantity)
		}
		switch err {
		case nil:
		case domain.ErrOwnShop:
			line.Issue = IssueOwnShop
		case domain.ErrOutOfStock:
			line.Issue = IssueOutOfStock
		default:
			line.Issue = IssueUnavailable
		}
		if line.Issue != "" {
			v.HasIssues = true
		} else {
			v.Subtotal += line.LineTotal
			v.ItemCount += it.Quantity
		}
		i, ok := idx[it.ShopID]
		if !ok {
			i = len(v.Shops)
			idx[it.ShopID] = i
			v.Shops = append(v.Shops, CartShopGroup{ShopID: it.ShopID, ShopName: shopName, Lines: []CartLine{}})
		}
		v.Shops[i].Lines = append(v.Shops[i].Lines, line)
		if line.Issue == "" {
			v.Shops[i].Subtotal += line.LineTotal
		}
	}
	return v
}

// AddToCart rejects own-shop products, unavailable products and out-of-stock variants.
func (s *Service) AddToCart(ctx context.Context, a *Actor, in CartItemInput) (*CartView, error) {
	if err := requireShopper(a); err != nil {
		return nil, err
	}
	if in.Quantity <= 0 {
		in.Quantity = 1
	}
	p, _, err := s.checkItem(ctx, a, in.ProductID, in.VariantID)
	if err != nil {
		return nil, err
	}
	c, err := s.loadCart(ctx, a.UserID)
	if err != nil {
		return nil, err
	}
	merged := false
	for i := range c.Items {
		if c.Items[i].ProductID == in.ProductID && c.Items[i].VariantID == in.VariantID {
			c.Items[i].Quantity = min(maxQty, c.Items[i].Quantity+in.Quantity)
			merged = true
		}
	}
	if !merged {
		if len(c.Items) >= 50 {
			return nil, domain.Validation(map[string]string{"cart": "too_many_items"})
		}
		c.Items = append(c.Items, domain.CartItem{ID: repository.NewID(), ProductID: p.ID, VariantID: in.VariantID, ShopID: p.ShopID, Quantity: min(maxQty, in.Quantity), AddedAt: s.now()})
	}
	if err := s.saveCart(ctx, c); err != nil {
		return nil, err
	}
	return s.cartView(ctx, a, c), nil
}

func (s *Service) UpdateCartItem(ctx context.Context, a *Actor, itemID string, qty int) (*CartView, error) {
	if err := requireShopper(a); err != nil {
		return nil, err
	}
	if qty < 0 || qty > maxQty {
		return nil, domain.Validation(map[string]string{"quantity": "out_of_range"})
	}
	c, err := s.loadCart(ctx, a.UserID)
	if err != nil {
		return nil, err
	}
	found := false
	kept := []domain.CartItem{}
	for _, it := range c.Items {
		if it.ID == itemID {
			found = true
			if qty == 0 {
				continue
			}
			it.Quantity = qty
		}
		kept = append(kept, it)
	}
	if !found {
		return nil, domain.ErrNotFound
	}
	c.Items = kept
	if err := s.saveCart(ctx, c); err != nil {
		return nil, err
	}
	return s.cartView(ctx, a, c), nil
}

func (s *Service) RemoveCartItem(ctx context.Context, a *Actor, itemID string) (*CartView, error) {
	return s.UpdateCartItem(ctx, a, itemID, 0)
}

// RemoveInvalidCartItems drops every flagged line in one step ("remove before checkout").
func (s *Service) RemoveInvalidCartItems(ctx context.Context, a *Actor) (*CartView, error) {
	if err := requireShopper(a); err != nil {
		return nil, err
	}
	c, err := s.loadCart(ctx, a.UserID)
	if err != nil {
		return nil, err
	}
	kept := []domain.CartItem{}
	for _, it := range c.Items {
		if _, _, err := s.checkItem(ctx, a, it.ProductID, it.VariantID); err == nil {
			kept = append(kept, it)
		}
	}
	c.Items = kept
	if err := s.saveCart(ctx, c); err != nil {
		return nil, err
	}
	return s.cartView(ctx, a, c), nil
}

// MergeCart restores a guest cart after sign-in/registration (FR-2.2). The merge rule for
// two existing carts is TBD (US-G4 #3); default: add guest lines, summing quantities up to
// the limit. Own-shop and unavailable lines are not added and are reported back
// (re-check after restoring a guest cart, SAD §5.2).
func (s *Service) MergeCart(ctx context.Context, a *Actor, items []CartItemInput) (*CartView, []string, error) {
	if err := requireShopper(a); err != nil {
		return nil, nil, err
	}
	c, err := s.loadCart(ctx, a.UserID)
	if err != nil {
		return nil, nil, err
	}
	var warnings []string
	for _, in := range items {
		if in.Quantity <= 0 {
			in.Quantity = 1
		}
		p, _, err := s.checkItem(ctx, a, in.ProductID, in.VariantID)
		if err != nil {
			if e, ok := domain.AsError(err); ok {
				warnings = append(warnings, e.Code+":"+in.ProductID)
			}
			continue
		}
		merged := false
		for i := range c.Items {
			if c.Items[i].ProductID == in.ProductID && c.Items[i].VariantID == in.VariantID {
				c.Items[i].Quantity = min(maxQty, c.Items[i].Quantity+in.Quantity)
				merged = true
			}
		}
		if !merged && len(c.Items) < 50 {
			c.Items = append(c.Items, domain.CartItem{ID: repository.NewID(), ProductID: p.ID, VariantID: in.VariantID, ShopID: p.ShopID, Quantity: min(maxQty, in.Quantity), AddedAt: s.now()})
		}
	}
	if err := s.saveCart(ctx, c); err != nil {
		return nil, nil, err
	}
	return s.cartView(ctx, a, c), warnings, nil
}

// ---------- favorites (synced across web and mobile through the account) ----------

func (s *Service) Favorites(ctx context.Context, a *Actor) ([]ProductView, error) {
	if err := requireShopper(a); err != nil {
		return nil, err
	}
	fav, err := s.r.Favorites.FindOne(ctx, bson.M{"customerId": a.UserID})
	if err == domain.ErrNotFound {
		return []ProductView{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []ProductView{}
	for i := len(fav.ProductIDs) - 1; i >= 0; i-- { // newest first
		p, err := s.r.Products.Get(ctx, fav.ProductIDs[i])
		if err != nil || p.Status == domain.ProductDeleted {
			continue
		}
		v := s.productView(p, a)
		v.IsFavorite = true
		out = append(out, v)
	}
	return out, nil
}

func (s *Service) AddFavorite(ctx context.Context, a *Actor, productID string) error {
	if err := requireShopper(a); err != nil {
		return err
	}
	p, err := s.r.Products.Get(ctx, productID)
	if err != nil || p.Status == domain.ProductDeleted {
		return domain.ErrNotFound
	}
	return s.r.Favorites.Upsert(ctx, bson.M{"customerId": a.UserID}, bson.M{"$addToSet": bson.M{"productIds": productID}, "$set": bson.M{"updatedAt": s.now()}, "$setOnInsert": bson.M{"_id": repository.NewID()}})
}

func (s *Service) RemoveFavorite(ctx context.Context, a *Actor, productID string) error {
	if err := requireShopper(a); err != nil {
		return err
	}
	_, err := s.r.Favorites.UpdateWhere(ctx, bson.M{"customerId": a.UserID}, bson.M{"$pull": bson.M{"productIds": productID}, "$set": bson.M{"updatedAt": s.now()}})
	return err
}
