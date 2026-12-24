package httpapi

import (
	"io"
	"net/http"
	"strconv"

	"github.com/Abdu1az1z01/flower_market_backend/internal/service"
)

func readAll(r *http.Request) ([]byte, error) { return io.ReadAll(r.Body) }

func init() { extraRoutes = append(extraRoutes, sellerRoutes, adminRoutes) }

var extraRoutes []func(*Server) []Route

func sellerRoutes(s *Server) []Route {
	svc := s.svc
	return []Route{
		{Method: "GET", Path: "/seller/shop", Tag: "Seller", Summary: "My shop", Access: Florist, Res: service.ShopView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.MyShop(r.Context(), a)
				return ok(w, 200, res, err)
			}},
		{Method: "PATCH", Path: "/seller/shop", Tag: "Seller", Summary: "Update shop profile, hours, map point, logo, photos", Access: Florist, Req: service.ShopUpdateInput{}, Res: service.ShopView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in service.ShopUpdateInput
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.UpdateMyShop(r.Context(), a, in)
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/seller/stats", Tag: "Seller", Summary: "Orders and revenue for a period (US-S7)", Access: Florist, Res: service.SellerStats{}, Query: []Param{{"from", "string", "date"}, {"to", "string", "date"}},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.SellerStats(r.Context(), a, qTime(r, "from"), qTime(r, "to"))
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/seller/products", Tag: "Seller", Summary: "My products", Access: Florist, Res: service.Page[service.ProductView]{}, Query: withPaging(Param{"status", "string", "published | hidden | out_of_stock | moderated"}, Param{"q", "string", ""}),
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.SellerProducts(r.Context(), a, service.SellerProductFilter{Status: r.URL.Query().Get("status"), Q: r.URL.Query().Get("q"), Page: qInt(r, "page", 1), Size: qInt(r, "pageSize", 20)})
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/seller/products", Tag: "Seller", Summary: "Publish a product immediately (1–10 images, variants, discount)", Access: Florist, Req: service.ProductInput{}, Res: service.ProductView{}, Status: 201,
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in service.ProductInput
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.CreateProduct(r.Context(), a, in)
				return ok(w, 201, res, err)
			}},
		{Method: "GET", Path: "/seller/products/{id}", Tag: "Seller", Summary: "One of my products", Access: Florist, Res: service.ProductView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.SellerProduct(r.Context(), a, r.PathValue("id"))
				return ok(w, 200, res, err)
			}},
		{Method: "PUT", Path: "/seller/products/{id}", Tag: "Seller", Summary: "Edit a product (orders keep their snapshots)", Access: Florist, Req: service.ProductInput{}, Res: service.ProductView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in service.ProductInput
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.UpdateProduct(r.Context(), a, r.PathValue("id"), in)
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/seller/products/{id}/visibility", Tag: "Seller", Summary: "Hide or show", Access: Florist, Req: VisibilityReq{}, Res: service.ProductView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in VisibilityReq
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.SetProductVisibility(r.Context(), a, r.PathValue("id"), in.Published)
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/seller/products/{id}/variants/{variantId}/stock", Tag: "Seller", Summary: "Manual In Stock / Out of Stock", Access: Florist, Req: StockReq{}, Res: service.ProductView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in StockReq
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.SetVariantStock(r.Context(), a, r.PathValue("id"), r.PathValue("variantId"), in.StockStatus)
				return ok(w, 200, res, err)
			}},
		{Method: "DELETE", Path: "/seller/products/{id}", Tag: "Seller", Summary: "Remove from the marketplace (history kept)", Access: Florist, Status: 204,
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				return done(w, svc.DeleteProduct(r.Context(), a, r.PathValue("id")))
			}},
		{Method: "GET", Path: "/seller/suborders", Tag: "Seller", Summary: "My shop's suborders", Access: Florist, Res: service.Page[service.SuborderView]{}, Query: withPaging(Param{"status", "string", "new | active | done | <status>"}),
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.SellerSuborders(r.Context(), a, service.SuborderFilter{Status: r.URL.Query().Get("status"), Page: qInt(r, "page", 1), Size: qInt(r, "pageSize", 20)})
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/seller/suborders/{id}", Tag: "Seller", Summary: "Suborder details (pickup slot, courier readiness)", Access: Florist, Res: service.SuborderView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.SellerSuborder(r.Context(), a, r.PathValue("id"))
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/seller/suborders/{id}/status", Tag: "Seller", Summary: "accepted → preparing → ready; pickup: picked_up", Access: Florist, Req: StatusReq{}, Res: service.SuborderView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in StatusReq
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.UpdateSuborderStatus(r.Context(), a, r.PathValue("id"), in.Status)
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/seller/suborders/{id}/unfulfillable", Tag: "Seller", Summary: "Report that the suborder can't be fulfilled", Access: Florist, Req: ReasonReq{}, Res: service.SuborderView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in ReasonReq
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.ReportUnfulfillable(r.Context(), a, r.PathValue("id"), in.Reason)
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/seller/custom-requests", Tag: "Seller", Summary: "Custom requests addressed to my shop", Access: Florist, Res: []service.CustomRequestView{}, Query: []Param{{"status", "string", ""}},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.SellerCustomRequests(r.Context(), a, r.URL.Query().Get("status"))
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/seller/custom-requests/{id}/offer", Tag: "Seller", Summary: "Send a price offer", Access: Florist, Req: service.OfferInput{}, Res: service.CustomRequestView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in service.OfferInput
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.SendOffer(r.Context(), a, r.PathValue("id"), in)
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/seller/custom-requests/{id}/reject", Tag: "Seller", Summary: "Decline a request", Access: Florist, Req: ReasonReq{}, Res: service.CustomRequestView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in ReasonReq
				_ = decode(r, &in)
				res, err := svc.RejectCustomRequest(r.Context(), a, r.PathValue("id"), in.Reason)
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/seller/custom-orders", Tag: "Seller", Summary: "Paid custom orders", Access: Florist, Res: []service.CustomOrderView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.SellerCustomOrders(r.Context(), a)
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/seller/custom-orders/{id}/status", Tag: "Seller", Summary: "paid → preparing → ready → completed", Access: Florist, Req: StatusReq{}, Res: service.CustomOrderView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in StatusReq
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.UpdateCustomOrderStatus(r.Context(), a, r.PathValue("id"), in.Status)
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/seller/reviews", Tag: "Seller", Summary: "Reviews of my products", Access: Florist, Res: service.Page[service.ReviewView]{}, Query: pagingParams,
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.SellerReviews(r.Context(), a, qInt(r, "page", 1), qInt(r, "pageSize", 20))
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/seller/payouts", Tag: "Seller", Summary: "Payout records (settlement TBD)", Access: Florist, Res: service.Page[service.PayoutView]{}, Query: pagingParams,
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.SellerPayouts(r.Context(), a, qInt(r, "page", 1), qInt(r, "pageSize", 20))
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/seller/verification", Tag: "Seller", Summary: "My verification status and documents", Access: Florist, Res: service.VerificationView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.MyVerification(r.Context(), a)
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/seller/verification/documents", Tag: "Seller", Summary: "Add documents (answer to an info request)", Access: Florist, Req: DocsReq{}, Res: service.VerificationView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in DocsReq
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.AddVerificationDocuments(r.Context(), a, in.Documents)
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/seller/appeal", Tag: "Appeals", Summary: "Appeal a shop suspension/block", Access: Florist, Req: ReasonReq{}, Res: service.AppealView{}, Status: 201,
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in ReasonReq
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.ShopAppeal(r.Context(), a, in.Reason)
				return ok(w, 201, res, err)
			}},
	}
}

func boolQ(r *http.Request, k string) *bool {
	if v, err := strconv.ParseBool(r.URL.Query().Get(k)); err == nil {
		return &v
	}
	return nil
}

func adminRoutes(s *Server) []Route {
	svc := s.svc
	return []Route{
		{Method: "GET", Path: "/admin/me", Tag: "Admin", Summary: "Current admin with permissions", Access: AdminAny, Res: service.UserView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.Me(r.Context(), a)
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/admin/stats", Tag: "Admin", Summary: "Platform statistics (permission: stats)", Access: AdminAny, Res: service.PlatformStats{}, Query: []Param{{"from", "string", ""}, {"to", "string", ""}},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.PlatformStats(r.Context(), a, qTime(r, "from"), qTime(r, "to"))
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/admin/users", Tag: "Admin", Summary: "Search accounts (permission: users)", Access: AdminAny, Res: service.Page[service.AdminUserView]{}, Query: withPaging(Param{"q", "string", ""}, Param{"role", "string", ""}, Param{"status", "string", ""}),
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				q := r.URL.Query()
				res, err := svc.AdminUsers(r.Context(), a, service.AdminUserFilter{Q: q.Get("q"), Role: q.Get("role"), Status: q.Get("status"), Page: qInt(r, "page", 1), Size: qInt(r, "pageSize", 20)})
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/admin/users/{id}", Tag: "Admin", Summary: "Account details", Access: AdminAny, Res: service.AdminUserView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.AdminUser(r.Context(), a, r.PathValue("id"))
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/admin/users/{id}/block", Tag: "Admin", Summary: "Block: revokes every session (FR-1.10)", Access: AdminAny, Req: ReasonReq{}, Res: service.AdminUserView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in ReasonReq
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.BlockUser(r.Context(), a, r.PathValue("id"), in.Reason)
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/admin/users/{id}/unblock", Tag: "Admin", Summary: "Unblock", Access: AdminAny, Req: ReasonReq{}, Res: service.AdminUserView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in ReasonReq
				_ = decode(r, &in)
				res, err := svc.UnblockUser(r.Context(), a, r.PathValue("id"), in.Reason)
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/admin/shops", Tag: "Admin", Summary: "Shops (permission: shops or verifications)", Access: AdminAny, Res: service.Page[service.AdminShopView]{}, Query: withPaging(Param{"q", "string", ""}, Param{"status", "string", ""}, Param{"verification", "string", ""}),
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				q := r.URL.Query()
				res, err := svc.AdminShops(r.Context(), a, service.AdminShopFilter{Q: q.Get("q"), Status: q.Get("status"), Verification: q.Get("verification"), Page: qInt(r, "page", 1), Size: qInt(r, "pageSize", 20)})
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/admin/shops/{id}/status", Tag: "Admin", Summary: "active | suspended | blocked (permission: shops)", Access: AdminAny, Req: StatusReq{}, Res: service.AdminShopView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in StatusReq
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.SetShopStatus(r.Context(), a, r.PathValue("id"), in.Status, in.Reason)
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/admin/verifications", Tag: "Admin", Summary: "Florist verifications (permission: verifications)", Access: AdminAny, Res: service.Page[service.AdminVerificationView]{}, Query: withPaging(Param{"status", "string", ""}),
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.AdminVerifications(r.Context(), a, r.URL.Query().Get("status"), qInt(r, "page", 1), qInt(r, "pageSize", 20))
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/admin/verifications/{id}", Tag: "Admin", Summary: "Documents via short-lived signed links (audited)", Access: AdminAny, Res: service.AdminVerificationView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.AdminVerification(r.Context(), a, r.PathValue("id"))
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/admin/verifications/{id}/decision", Tag: "Admin", Summary: "verified | rejected | info_requested (shop keeps working)", Access: AdminAny, Req: StatusReq{}, Res: service.AdminVerificationView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in StatusReq
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.DecideVerification(r.Context(), a, r.PathValue("id"), in.Status, in.Note)
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/admin/products", Tag: "Admin", Summary: "Products for moderation (permission: products)", Access: AdminAny, Res: service.Page[service.ProductView]{}, Query: withPaging(Param{"q", "string", ""}, Param{"moderated", "boolean", ""}, Param{"shopId", "string", ""}),
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.AdminProducts(r.Context(), a, r.URL.Query().Get("q"), boolQ(r, "moderated"), r.URL.Query().Get("shopId"), qInt(r, "page", 1), qInt(r, "pageSize", 20))
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/admin/products/{id}/moderate", Tag: "Admin", Summary: "hide | restore", Access: AdminAny, Req: ModerateReq{}, Res: service.ProductView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in ModerateReq
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.ModerateProduct(r.Context(), a, r.PathValue("id"), in.Action, in.Reason)
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/admin/orders", Tag: "Admin", Summary: "Master orders (permission: orders); no chat content", Access: AdminAny, Res: service.Page[service.AdminOrderView]{}, Query: withPaging(Param{"q", "string", "order number"}, Param{"status", "string", ""}, Param{"shopId", "string", ""}, Param{"method", "string", ""}),
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				q := r.URL.Query()
				res, err := svc.AdminOrders(r.Context(), a, service.AdminOrderFilter{Q: q.Get("q"), Status: q.Get("status"), ShopID: q.Get("shopId"), Method: q.Get("method"), Page: qInt(r, "page", 1), Size: qInt(r, "pageSize", 20)})
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/admin/orders/{id}", Tag: "Admin", Summary: "Order with suborders, payment and delivery", Access: AdminAny, Res: service.AdminOrderView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.AdminOrder(r.Context(), a, r.PathValue("id"))
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/admin/orders/{id}/cancel", Tag: "Admin", Summary: "Administrative cancellation (audited)", Access: AdminAny, Req: ReasonReq{}, Res: service.AdminOrderView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in ReasonReq
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.AdminCancelOrder(r.Context(), a, r.PathValue("id"), in.Reason)
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/admin/reports", Tag: "Admin", Summary: "Reports (permission: reports)", Access: AdminAny, Res: service.Page[service.ReportView]{}, Query: withPaging(Param{"status", "string", ""}, Param{"targetType", "string", ""}),
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.AdminReports(r.Context(), a, r.URL.Query().Get("status"), r.URL.Query().Get("targetType"), qInt(r, "page", 1), qInt(r, "pageSize", 20))
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/admin/reports/{id}/resolve", Tag: "Admin", Summary: "Resolve or dismiss, with optional sanction", Access: AdminAny, Req: service.ResolveReportInput{}, Res: service.ReportView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in service.ResolveReportInput
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.ResolveReport(r.Context(), a, r.PathValue("id"), in)
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/admin/appeals", Tag: "Admin", Summary: "Appeals (permission: appeals)", Access: AdminAny, Res: service.Page[service.AppealView]{}, Query: withPaging(Param{"status", "string", ""}),
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.AdminAppeals(r.Context(), a, r.URL.Query().Get("status"), qInt(r, "page", 1), qInt(r, "pageSize", 20))
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/admin/appeals/{id}/decision", Tag: "Admin", Summary: "approved | rejected", Access: AdminAny, Req: DecisionReq{}, Res: service.AppealView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in DecisionReq
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.DecideAppeal(r.Context(), a, r.PathValue("id"), in.Decision, in.Note)
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/admin/categories", Tag: "Admin", Summary: "All categories incl. inactive", Access: AdminAny, Res: []service.CategoryView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.Categories(r.Context(), true)
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/admin/categories", Tag: "Admin", Summary: "Create a category (permission: categories)", Access: AdminAny, Req: service.CategoryInput{}, Res: service.CategoryView{}, Status: 201,
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in service.CategoryInput
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.CreateCategory(r.Context(), a, in)
				return ok(w, 201, res, err)
			}},
		{Method: "PUT", Path: "/admin/categories/{id}", Tag: "Admin", Summary: "Update a category", Access: AdminAny, Req: service.CategoryInput{}, Res: service.CategoryView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in service.CategoryInput
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.UpdateCategory(r.Context(), a, r.PathValue("id"), in)
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/admin/audit", Tag: "Admin", Summary: "Audit log, read only (permission: audit)", Access: AdminAny, Res: service.Page[service.AuditView]{}, Query: withPaging(Param{"adminId", "string", ""}, Param{"action", "string", "prefix"}),
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.AuditLog(r.Context(), a, r.URL.Query().Get("adminId"), r.URL.Query().Get("action"), qInt(r, "page", 1), qInt(r, "pageSize", 50))
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/admin/security-events", Tag: "Admin", Summary: "Sign-in and security events (permission: audit)", Access: AdminAny, Res: service.Page[service.SecurityEventView]{}, Query: withPaging(Param{"type", "string", ""}),
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.SecurityEvents(r.Context(), a, r.URL.Query().Get("type"), qInt(r, "page", 1), qInt(r, "pageSize", 50))
				return ok(w, 200, res, err)
			}},
		{Method: "GET", Path: "/admin/admins", Tag: "Super Admin", Summary: "Admin accounts", Access: Super, Res: []service.AdminAccountView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.AdminAccounts(r.Context(), a)
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/admin/admins", Tag: "Super Admin", Summary: "Create a subordinate admin with permissions", Access: Super, Req: service.CreateAdminInput{}, Res: service.AdminAccountView{}, Status: 201,
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in service.CreateAdminInput
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.CreateAdmin(r.Context(), a, in)
				return ok(w, 201, res, err)
			}},
		{Method: "PUT", Path: "/admin/admins/{id}/permissions", Tag: "Super Admin", Summary: "Assign, change or revoke permissions", Access: Super, Req: PermsReq{}, Res: service.AdminAccountView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				var in PermsReq
				if err := decode(r, &in); err != nil {
					return err
				}
				res, err := svc.SetAdminPermissions(r.Context(), a, r.PathValue("id"), in.Permissions)
				return ok(w, 200, res, err)
			}},
		{Method: "POST", Path: "/admin/admins/{id}/reset-2fa", Tag: "Super Admin", Summary: "Re-enrol an admin's authenticator", Access: Super, Res: service.AdminAccountView{},
			H: func(w http.ResponseWriter, r *http.Request, a *service.Actor) error {
				res, err := svc.ResetAdminTwoFactor(r.Context(), a, r.PathValue("id"))
				return ok(w, 200, res, err)
			}},
	}
}
