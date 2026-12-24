package httpapi

import (
	"net/http"
	"time"

	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/service"
)

type H = func(w http.ResponseWriter, r *http.Request, a *service.Actor) error

// ok writes a service result.
func ok(w http.ResponseWriter, status int, v any, err error) error {
	if err != nil {
		return err
	}
	writeJSON(w, status, v)
	return nil
}

func done(w http.ResponseWriter, err error) error {
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// small request DTOs
type (
	TokenReq struct {
		RefreshToken string `json:"refreshToken"`
	}
	TwoFactorReq struct {
		ChallengeToken string `json:"challengeToken"`
		Code           string `json:"code"`
	}
	EmailReq struct {
		Email string `json:"email"`
	}
	ResetReq struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	PasswordChangeReq struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	DeleteAccountReq struct {
		Password string `json:"password"`
	}
	DeviceReq struct {
		Token    string `json:"token"`
		Platform string `json:"platform"`
	}
	QtyReq struct {
		Quantity int `json:"quantity"`
	}
	MergeReq struct {
		Items []service.CartItemInput `json:"items"`
	}
	MergeRes struct {
		Cart     *service.CartView `json:"cart"`
		Warnings []string          `json:"warnings"`
	}
	ReasonReq struct {
		Reason string `json:"reason"`
	}
	DecisionReq struct {
		Decision string `json:"decision"`
		Note     string `json:"note"`
	}
	StatusReq struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
		Note   string `json:"note"`
	}
	VisibilityReq struct {
		Published bool `json:"published"`
	}
	StockReq struct {
		StockStatus string `json:"stockStatus"`
	}
	DocsReq struct {
		Documents []service.DocumentInput `json:"documents"`
	}
	ModerateReq struct {
		Action string `json:"action"`
		Reason string `json:"reason"`
	}
	PermsReq struct {
		Permissions []string `json:"permissions"`
	}
	BlockedAppealReq struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		Reason   string `json:"reason"`
	}
	OKRes struct {
		OK bool `json:"ok"`
	}
)

var pagingParams = []Param{{"page", "integer", "1-based page"}, {"pageSize", "integer", "items per page (max 100)"}}

func withPaging(p ...Param) []Param { return append(p, pagingParams...) }

func (s *Server) allRoutes() []Route {
	svc := s.svc
	return []Route{
		// ---------------- auth ----------------
		{Method: "POST", Path: "/auth/register", Tag: "Auth", Summary: "Create a Customer account (no Buyer/Seller choice, FR-1.1); merges a guest cart", Req: service.RegisterInput{}, Res: service.AuthResult{}, Status: 201, Limit: "auth",
			H: func(w http.ResponseWriter, r *http.Request, _ *service.Actor) error {
				var in service.RegisterInput
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.Register(r.Context(), in, clientIP(r), r.UserAgent())
				return ok(w, 201, res, err)
			}},
		{Method: "POST", Path: "/auth/login", Tag: "Auth", Summary: "Single sign-in for every role; admins receive a 2FA challenge", Req: service.LoginInput{}, Res: service.AuthResult{}, Limit: "auth",
			H: func(w http.ResponseWriter, r *http.Request, _ *service.Actor) error {
				var in service.LoginInput
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.Login(r.Context(), in, clientIP(r), r.UserAgent())
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/auth/2fa/verify", Tag: "Auth", Summary: "Complete admin sign-in with the authenticator code (FR-1.7)", Req: TwoFactorReq{}, Res: service.AuthResult{}, Limit: "auth",
			H: func(w http.ResponseWriter, r *http.Request, _ *service.Actor) error {
				var in TwoFactorReq
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.VerifyTwoFactor(r.Context(), in.ChallengeToken, in.Code, clientIP(r), r.UserAgent())
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/auth/refresh", Tag: "Auth", Summary: "Rotate the refresh token; returns current roles", Req: TokenReq{}, Res: service.AuthResult{}, Limit: "auth",
			H: func(w http.ResponseWriter, r *http.Request, _ *service.Actor) error {
				var in TokenReq
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.Refresh(r.Context(), in.RefreshToken, clientIP(r), r.UserAgent())
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/auth/logout", Tag: "Auth", Summary: "Revoke a refresh token", Req: TokenReq{}, Status: 204,
			H: func(w http.ResponseWriter, r *http.Request, _ *service.Actor) error {
				var in TokenReq
				if err := decode(r, &in); err != nil {
					return err
				}
				return done(w, svc.Logout(r.Context(), in.RefreshToken))
			}},
		{Method: "POST", Path: "/auth/password/forgot", Tag: "Auth", Summary: "Email a single-use, time-limited reset link (FR-1.9)", Req: EmailReq{}, Res: OKRes{}, Status: 202, Limit: "auth",
			H: func(w http.ResponseWriter, r *http.Request, _ *service.Actor) error {
				var in EmailReq
				if err := decode(r, &in); err != nil {
					return err
				}
				return ok(w, 202, OKRes{true}, svc.ForgotPassword(r.Context(), in.Email, clientIP(r)))
			}},
		{Method: "POST", Path: "/auth/password/reset", Tag: "Auth", Summary: "Set a new password with the reset token; revokes all sessions", Req: ResetReq{}, Res: OKRes{}, Limit: "auth",
			H: func(w http.ResponseWriter, r *http.Request, _ *service.Actor) error {
				var in ResetReq
				if err := decode(r, &in); err != nil {
					return err
				}
				return ok(w, 200, OKRes{true}, svc.ResetPassword(r.Context(), in.Token, in.Password, clientIP(r)))
			}},
		{Method: "POST", Path: "/appeals/blocked", Tag: "Appeals", Summary: "Blocked account appeals with email+password, no session issued (US-B11)", Req: BlockedAppealReq{}, Res: service.AppealView{}, Status: 201, Limit: "auth",
			H: func(w http.ResponseWriter, r *http.Request, _ *service.Actor) error {
				var in BlockedAppealReq
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.BlockedAppeal(r.Context(), in.Email, in.Password, in.Reason, clientIP(r))
				return ok(w, 201, res, err)
			}},

		// ---------------- me / profile ----------------
		{Method: "GET", Path: "/me", Tag: "Profile", Summary: "Current user, roles and seller state", Access: User, Res: service.UserView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.Me(r.Context(), a)
				return ok(w, 200, res, err)
			}},
		{Method: "PATCH", Path: "/me", Tag: "Profile", Summary: "Update profile, language, display currency, notification settings", Access: User, Req: service.ProfileInput{}, Res: service.UserView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in service.ProfileInput
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.UpdateProfile(r.Context(), a, in)
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/me/password", Tag: "Profile", Summary: "Change password", Access: User, Req: PasswordChangeReq{}, Status: 204, Limit: "auth",
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in PasswordChangeReq
				if err := decode(r, &in); err != nil {
					return err
				}
				return done(w, svc.ChangePassword(r.Context(), a, in.CurrentPassword, in.NewPassword))
			}},
		{Method: "POST", Path: "/me/addresses", Tag: "Profile", Summary: "Add a saved address", Access: Shopper, Req: service.AddressInput{}, Res: service.UserView{}, Status: 201,
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in service.AddressInput
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.AddAddress(r.Context(), a, in)
				return ok(w, 201, res, err)
			}},
		{Method: "PUT", Path: "/me/addresses/{id}", Tag: "Profile", Summary: "Update a saved address", Access: Shopper, Req: service.AddressInput{}, Res: service.UserView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in service.AddressInput
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.UpdateAddress(r.Context(), a, r.PathValue("id"), in)
				return ok(w, 200, res, err)
			}},
		{Method: "DELETE", Path: "/me/addresses/{id}", Tag: "Profile", Summary: "Delete a saved address", Access: Shopper, Res: service.UserView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.DeleteAddress(r.Context(), a, r.PathValue("id"))
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/me/delete", Tag: "Profile", Summary: "Delete account: personal data anonymised, financial records kept (FR-9.4)", Access: User, Req: DeleteAccountReq{}, Status: 204, Limit: "auth",
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in DeleteAccountReq
				if err := decode(r, &in); err != nil {
					return err
				}
				return done(w, svc.DeleteAccount(r.Context(), a, in.Password))
			}},
		{Method: "POST", Path: "/me/devices", Tag: "Notifications", Summary: "Register a push token", Access: User, Req: DeviceReq{}, Status: 204,
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in DeviceReq
				if err := decode(r, &in); err != nil {
					return err
				}
				return done(w, svc.RegisterDevice(r.Context(), a, in.Token, in.Platform))
			}},
		{Method: "POST", Path: "/me/become-seller", Tag: "Seller onboarding", Summary: "Become a Seller from Profile: one active shop + florist role on the same account (FR-1.2)", Access: Shopper, Req: service.BecomeSellerInput{}, Res: service.BecomeSellerResult{}, Status: 201,
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in service.BecomeSellerInput
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.BecomeSeller(r.Context(), a, in)
				return ok(w, 201, res, err)
			}},

		// ---------------- uploads ----------------
		{Method: "POST", Path: "/uploads", Tag: "Files", Summary: "Upload a file (multipart field \"file\"; form field \"kind\"); type & size validated", Access: User, Res: service.FileView{}, Status: 201, Raw: true,
			Query: []Param{{"kind", "string", "product_image | shop_image | avatar | verification_document | chat_attachment | reference_photo"}},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				f, hdr, err := r.FormFile("file")
				if err != nil {
					return badRequest{"multipart field \"file\" is required"}
				}
				defer f.Close()
				kind := r.FormValue("kind")
				if kind == "" {
					kind = r.URL.Query().Get("kind")
				}
				res, err := svc.Upload(r.Context(), a, kind, hdr.Filename, f)
				return ok(w, 201, res, err)
			}},

		// ---------------- catalog (public) ----------------
		{Method: "GET", Path: "/categories", Tag: "Catalog", Summary: "Category reference list (managed by admins)", Res: []service.CategoryView{},
			H: func(w http.ResponseWriter, r *http.Request, _ *service.Actor) error {
				res, err := svc.Categories(r.Context(), false)
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/products", Tag: "Catalog", Summary: "Search with combined filters, sorted by popularity/rating (FR-2.3)", Res: service.Page[service.ProductView]{},
			Query: withPaging(Param{"q", "string", "text"}, Param{"categoryId", "string", ""}, Param{"flower", "string", "comma separated"}, Param{"occasion", "string", "comma separated"},
				Param{"color", "string", "comma separated"}, Param{"minPrice", "integer", "minor units"}, Param{"maxPrice", "integer", "minor units"}, Param{"minRating", "number", ""},
				Param{"shopId", "string", ""}, Param{"lat", "number", ""}, Param{"lng", "number", ""}, Param{"radiusKm", "number", ""}, Param{"inStock", "boolean", ""}, Param{"discounted", "boolean", ""},
				Param{"sort", "string", "popular | rating | price_asc | price_desc | distance | newest"}),
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				q := r.URL.Query()
				in := service.SearchInput{Q: q.Get("q"), CategoryID: q.Get("categoryId"), Flower: qList(r, "flower"), Occasion: qList(r, "occasion"), Color: qList(r, "color"),
					MinPrice: qInt64(r, "minPrice"), MaxPrice: qInt64(r, "maxPrice"), ShopID: q.Get("shopId"), Lat: qFloat(r, "lat"), Lng: qFloat(r, "lng"),
					InStock: q.Get("inStock") == "true", Discounted: q.Get("discounted") == "true", Sort: q.Get("sort"), Page: qInt(r, "page", 1), Size: qInt(r, "pageSize", 20)}
				if v := qFloat(r, "minRating"); v != nil {
					in.MinRating = *v
				}
				if v := qFloat(r, "radiusKm"); v != nil {
					in.RadiusKm = *v
				}
				res, err := svc.Search(r.Context(), a, in)
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/products/{id}", Tag: "Catalog", Summary: "Product details; isOwn=true for the viewer's own product (no Add to cart)", Res: service.ProductView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.GetProduct(r.Context(), a, r.PathValue("id"))
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/products/{id}/reviews", Tag: "Catalog", Summary: "Verified-purchase reviews", Res: service.Page[service.ReviewView]{}, Query: pagingParams,
			H: func(w http.ResponseWriter, r *http.Request, _ *service.Actor) error {
				res, err := svc.ProductReviews(r.Context(), r.PathValue("id"), qInt(r, "page", 1), qInt(r, "pageSize", 20))
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/shops", Tag: "Catalog", Summary: "Shops list / map (mapOnly=true returns shops with coordinates)", Res: service.Page[service.ShopView]{},
			Query: withPaging(Param{"q", "string", ""}, Param{"city", "string", ""}, Param{"lat", "number", ""}, Param{"lng", "number", ""}, Param{"radiusKm", "number", ""}, Param{"openNow", "boolean", ""}, Param{"mapOnly", "boolean", ""}),
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				q := r.URL.Query()
				in := service.ShopSearchInput{Q: q.Get("q"), City: q.Get("city"), Lat: qFloat(r, "lat"), Lng: qFloat(r, "lng"), OpenNow: q.Get("openNow") == "true",
					MapOnly: q.Get("mapOnly") == "true", Page: qInt(r, "page", 1), Size: qInt(r, "pageSize", 0)}
				if v := qFloat(r, "radiusKm"); v != nil {
					in.RadiusKm = *v
				}
				res, err := svc.SearchShops(r.Context(), a, in)
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/shops/{id}", Tag: "Catalog", Summary: "Shop details with route link", Res: service.ShopView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.GetShop(r.Context(), a, r.PathValue("id"))
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/recommendations", Tag: "Catalog", Summary: "Personal recommendations (FR-2.9)", Res: []service.ProductView{}, Query: []Param{{"limit", "integer", ""}},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.Recommendations(r.Context(), a, qInt(r, "limit", 12))
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/fx/rates", Tag: "Catalog", Summary: "Display-currency rates; charge currency is the base currency (FR-2.8)", Res: service.FXView{},
			H: func(w http.ResponseWriter, r *http.Request, _ *service.Actor) error {
				res, err := svc.Rates(r.Context())
				return ok(w, 200, res, err)
			}},

		// ---------------- cart & favorites ----------------
		{Method: "GET", Path: "/cart", Tag: "Cart", Summary: "Multi-shop cart; lines with issues (own shop, out of stock) block checkout", Access: Shopper, Res: service.CartView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.Cart(r.Context(), a)
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/cart/items", Tag: "Cart", Summary: "Add an item (own-shop products rejected)", Access: Shopper, Req: service.CartItemInput{}, Res: service.CartView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in service.CartItemInput
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.AddToCart(r.Context(), a, in)
				return ok(w, 200, res, err)
			}},
		{Method: "PATCH", Path: "/cart/items/{id}", Tag: "Cart", Summary: "Change quantity (0 removes)", Access: Shopper, Req: QtyReq{}, Res: service.CartView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in QtyReq
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.UpdateCartItem(r.Context(), a, r.PathValue("id"), in.Quantity)
				return ok(w, 200, res, err)
			}},
		{Method: "DELETE", Path: "/cart/items/{id}", Tag: "Cart", Summary: "Remove a line", Access: Shopper, Res: service.CartView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.RemoveCartItem(r.Context(), a, r.PathValue("id"))
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/cart/remove-invalid", Tag: "Cart", Summary: "Remove every line that can't be bought", Access: Shopper, Res: service.CartView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.RemoveInvalidCartItems(r.Context(), a)
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/cart/merge", Tag: "Cart", Summary: "Restore a guest cart after sign-in (re-checks ownership)", Access: Shopper, Req: MergeReq{}, Res: MergeRes{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in MergeReq
				if err := decode(r, &in); err != nil {
					return err
				}
				c, warn, err := svc.MergeCart(r.Context(), a, in.Items)
				if warn == nil {
					warn = []string{}
				}
				return ok(w, 200, MergeRes{c, warn}, err)
			}},
		{Method: "GET", Path: "/favorites", Tag: "Cart", Summary: "Favorites (synced across web and mobile)", Access: Shopper, Res: []service.ProductView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.Favorites(r.Context(), a)
				return ok(w, 200, res, err)
			}},
		{Method: "PUT", Path: "/favorites/{productId}", Tag: "Cart", Summary: "Add to favorites", Access: Shopper, Status: 204,
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				return done(w, svc.AddFavorite(r.Context(), a, r.PathValue("productId")))
			}},
		{Method: "DELETE", Path: "/favorites/{productId}", Tag: "Cart", Summary: "Remove from favorites", Access: Shopper, Status: 204,
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				return done(w, svc.RemoveFavorite(r.Context(), a, r.PathValue("productId")))
			}},

		// ---------------- checkout & orders ----------------
		{Method: "POST", Path: "/checkout/quote", Tag: "Orders", Summary: "Totals and the single delivery fee before ordering (US-B5)", Access: Shopper, Req: service.CheckoutInput{}, Res: service.QuoteView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in service.CheckoutInput
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.Quote(r.Context(), a, in)
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/orders", Tag: "Orders", Summary: "Checkout: one Master Order + one Suborder per shop. Send an Idempotency-Key header.", Access: Shopper, Req: service.CheckoutInput{}, Res: service.OrderView{}, Status: 201,
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in service.CheckoutInput
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.PlaceOrder(r.Context(), a, in, r.Header.Get("Idempotency-Key"))
				return ok(w, 201, res, err)
			}},
		{Method: "GET", Path: "/orders", Tag: "Orders", Summary: "My orders with suborder statuses", Access: Shopper, Res: service.Page[service.OrderView]{}, Query: withPaging(Param{"status", "string", "active | completed | <status>"}),
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.MyOrders(r.Context(), a, service.OrderFilter{Status: r.URL.Query().Get("status"), Page: qInt(r, "page", 1), Size: qInt(r, "pageSize", 20)})
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/orders/{id}", Tag: "Orders", Summary: "Order details, payment and combined delivery", Access: Shopper, Res: service.OrderView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.MyOrder(r.Context(), a, r.PathValue("id"))
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/orders/{id}/tracking", Tag: "Orders", Summary: "ETA/courier location when the partner supports it (FR-4.11)", Access: Shopper, Res: service.DeliveryView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.Tracking(r.Context(), a, r.PathValue("id"))
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/orders/{id}/cancel", Tag: "Orders", Summary: "Cancel before delivery; online payments are refunded in full", Access: Shopper, Req: ReasonReq{}, Res: service.OrderView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in ReasonReq
				_ = decode(r, &in)
				res, err := svc.CancelOrder(r.Context(), a, r.PathValue("id"), in.Reason)
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/orders/{id}/decision", Tag: "Orders", Summary: "After a shop can't fulfil: cancel_all | continue (FR-5.9)", Access: Shopper, Req: DecisionReq{}, Res: service.OrderView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in DecisionReq
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.Decide(r.Context(), a, r.PathValue("id"), in.Decision)
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/orders/{id}/pay", Tag: "Orders", Summary: "New payment session for an unpaid order", Access: Shopper, Res: service.PaymentView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.RetryPayment(r.Context(), a, r.PathValue("id"))
				return ok(w, 200, res, err)
			}},

		// ---------------- reviews, reports, appeals ----------------
		{Method: "POST", Path: "/reviews", Tag: "Reviews", Summary: "Review a received product (one per customer+product+suborder)", Access: Shopper, Req: service.ReviewInput{}, Res: service.ReviewView{}, Status: 201,
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in service.ReviewInput
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.CreateReview(r.Context(), a, in)
				return ok(w, 201, res, err)
			}},
		{Method: "GET", Path: "/reviews/pending", Tag: "Reviews", Summary: "Purchases I can still review", Access: Shopper, Res: []service.ReviewableItem{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.Reviewable(r.Context(), a)
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/reports", Tag: "Reports", Summary: "Report a product, shop, user or review", Access: Shopper, Req: service.ReportInput{}, Res: service.ReportView{}, Status: 201,
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in service.ReportInput
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.CreateReport(r.Context(), a, in)
				return ok(w, 201, res, err)
			}},
		{Method: "GET", Path: "/reports", Tag: "Reports", Summary: "My reports", Access: Shopper, Res: []service.ReportView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.MyReports(r.Context(), a)
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/appeals", Tag: "Appeals", Summary: "My appeals", Access: User, Res: []service.AppealView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.MyAppeals(r.Context(), a)
				return ok(w, 200, res, err)
			}},

		// ---------------- custom bouquet ----------------
		{Method: "POST", Path: "/custom-requests", Tag: "Custom bouquet", Summary: "Request a custom bouquet from another owner's shop", Access: Shopper, Req: service.CustomRequestInput{}, Res: service.CustomRequestView{}, Status: 201,
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in service.CustomRequestInput
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.CreateCustomRequest(r.Context(), a, in)
				return ok(w, 201, res, err)
			}},
		{Method: "GET", Path: "/custom-requests", Tag: "Custom bouquet", Summary: "My custom requests", Access: Shopper, Res: []service.CustomRequestView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.MyCustomRequests(r.Context(), a)
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/custom-requests/{id}", Tag: "Custom bouquet", Summary: "Request details (customer or the shop's florist)", Access: User, Res: service.CustomRequestView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.CustomRequest(r.Context(), a, r.PathValue("id"))
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/custom-requests/{id}/accept", Tag: "Custom bouquet", Summary: "Accept the offer → separate custom order with its own payment", Access: Shopper, Req: service.AcceptOfferInput{}, Res: service.CustomOrderView{}, Status: 201,
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in service.AcceptOfferInput
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.AcceptOffer(r.Context(), a, r.PathValue("id"), in)
				return ok(w, 201, res, err)
			}},
		{Method: "POST", Path: "/custom-requests/{id}/decline", Tag: "Custom bouquet", Summary: "Decline the offer (nothing is charged)", Access: Shopper, Res: service.CustomRequestView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.DeclineOffer(r.Context(), a, r.PathValue("id"))
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/custom-requests/{id}/cancel", Tag: "Custom bouquet", Summary: "Withdraw a request", Access: Shopper, Res: service.CustomRequestView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.CancelCustomRequest(r.Context(), a, r.PathValue("id"))
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/custom-orders", Tag: "Custom bouquet", Summary: "My custom bouquet orders", Access: Shopper, Res: []service.CustomOrderView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.MyCustomOrders(r.Context(), a)
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/custom-orders/{id}", Tag: "Custom bouquet", Summary: "Custom order details", Access: User, Res: service.CustomOrderView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.CustomOrder(r.Context(), a, r.PathValue("id"))
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/custom-orders/{id}/pay", Tag: "Custom bouquet", Summary: "Payment session for the custom order", Access: Shopper, Res: service.PaymentView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.PayCustomOrder(r.Context(), a, r.PathValue("id"))
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/custom-orders/{id}/cancel", Tag: "Custom bouquet", Summary: "Cancel before preparation (default rule; TBD-08)", Access: Shopper, Res: service.CustomOrderView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.CancelCustomOrder(r.Context(), a, r.PathValue("id"))
				return ok(w, 200, res, err)
			}},

		// ---------------- chat & notifications ----------------
		{Method: "GET", Path: "/conversations", Tag: "Chat", Summary: "My chats (as=florist for the shop side)", Access: User, Res: []service.ConversationView{}, Query: []Param{{"as", "string", "customer | florist"}},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.Conversations(r.Context(), a, r.URL.Query().Get("as"))
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/conversations/{id}", Tag: "Chat", Summary: "One chat (participants only)", Access: User, Res: service.ConversationView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.Conversation(r.Context(), a, r.PathValue("id"))
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/conversations/{id}/messages", Tag: "Chat", Summary: "Message history, oldest first", Access: User, Res: []service.MessageView{}, Query: []Param{{"before", "string", "RFC3339"}, {"limit", "integer", ""}},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var before *time.Time
				if t := qTime(r, "before"); !t.IsZero() {
					before = &t
				}
				res, err := svc.Messages(r.Context(), a, r.PathValue("id"), before, qInt(r, "limit", 50))
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/conversations/{id}/messages", Tag: "Chat", Summary: "Send text and/or photos", Access: User, Req: service.MessageInput{}, Res: service.MessageView{}, Status: 201,
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in service.MessageInput
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.SendMessage(r.Context(), a, r.PathValue("id"), in)
				return ok(w, 201, res, err)
			}},
		{Method: "GET", Path: "/notifications", Tag: "Notifications", Summary: "In-app notifications", Access: User, Res: service.NotificationList{}, Query: withPaging(Param{"unread", "boolean", ""}),
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.Notifications(r.Context(), a, qInt(r, "page", 1), qInt(r, "pageSize", 20), r.URL.Query().Get("unread") == "true")
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/notifications/{id}/read", Tag: "Notifications", Summary: "Mark as read", Access: User, Status: 204,
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				return done(w, svc.MarkNotificationRead(r.Context(), a, r.PathValue("id")))
			}},
		{Method: "POST", Path: "/notifications/read-all", Tag: "Notifications", Summary: "Mark all as read", Access: User, Status: 204,
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				return done(w, svc.MarkAllNotificationsRead(r.Context(), a))
			}},

		// ---------------- webhooks ----------------
		{Method: "POST", Path: "/webhooks/payments", Tag: "Webhooks", Summary: "Payment provider callback (signature header X-Signature, idempotent)", Res: OKRes{}, Raw: true,
			H: func(w http.ResponseWriter, r *http.Request, _ *service.Actor) error {
				body, err := readAll(r)
				if err != nil {
					return err
				}
				return ok(w, 200, OKRes{true}, svc.HandlePaymentWebhook(r.Context(), r.Header.Get("X-Signature"), body))
			}},
		{Method: "POST", Path: "/webhooks/delivery", Tag: "Webhooks", Summary: "Delivery partner callback (signature header X-Signature, idempotent)", Res: OKRes{}, Raw: true,
			H: func(w http.ResponseWriter, r *http.Request, _ *service.Actor) error {
				body, err := readAll(r)
				if err != nil {
					return err
				}
				return ok(w, 200, OKRes{true}, svc.HandleDeliveryWebhook(r.Context(), r.Header.Get("X-Signature"), body))
			}},
	}
}

var _ = domain.RoleCustomer
