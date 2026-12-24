package service

import (
	"context"
	"regexp"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/repository"
)

// ---------- Seller onboarding: "Become a Seller" from Profile (FR-1.2, FR-3.11, SAD §6.1) ----------

type BecomeSellerInput struct {
	ShopName     string                `json:"shopName"`
	Description  string                `json:"description"`
	Address      string                `json:"address"`
	City         string                `json:"city"`
	Phone        string                `json:"phone"`
	Location     *domain.GeoPoint      `json:"location"`
	OpeningHours []domain.OpeningHours `json:"openingHours"`
	TimeZone     string                `json:"timeZone"`
	LogoFileID   string                `json:"logoFileId"`
	// Verification documents uploaded beforehand as kind=verification_document.
	Documents   []DocumentInput `json:"documents"`
	AcceptTerms bool            `json:"acceptTerms"`
}

type DocumentInput struct {
	FileID string `json:"fileId"`
	Type   string `json:"type"` // business_registration | id_document | lease | other
}

type BecomeSellerResult struct {
	Shop ShopView `json:"shop"`
	User UserView `json:"user"`
	// Fresh tokens carry the florist role, so the Seller Dashboard opens without a new sign-in.
	Tokens *Tokens `json:"tokens"`
	// AlreadySeller is true when the request was a repeat (idempotent, no second shop).
	AlreadySeller bool `json:"alreadySeller"`
}

var hhmm = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

func validateHours(h []domain.OpeningHours, fe fieldErrs) []domain.OpeningHours {
	if len(h) == 0 {
		fe.add("openingHours", "required")
		return nil
	}
	seen := map[int]bool{}
	out := []domain.OpeningHours{}
	for _, d := range h {
		if d.Day < 0 || d.Day > 6 || seen[d.Day] {
			fe.add("openingHours", "invalid_day")
			continue
		}
		seen[d.Day] = true
		if !d.Closed && (!hhmm.MatchString(d.Open) || !hhmm.MatchString(d.Close) || d.Close <= d.Open) {
			fe.add("openingHours", "invalid_hours")
			continue
		}
		out = append(out, d)
	}
	return out
}

func validLocation(p *domain.GeoPoint) bool {
	return p != nil && p.Lat >= -90 && p.Lat <= 90 && p.Lng >= -180 && p.Lng <= 180 && !(p.Lat == 0 && p.Lng == 0)
}

var docTypes = map[string]bool{"business_registration": true, "id_document": true, "lease": true, "other": true}

// BecomeSeller turns the signed-in Customer into Customer+Florist with exactly one active
// shop. It is atomic where transactions are available and idempotent: a repeat request
// returns the existing shop (shops.ownerId is unique).
func (s *Service) BecomeSeller(ctx context.Context, a *Actor, in BecomeSellerInput) (*BecomeSellerResult, error) {
	if a == nil {
		return nil, domain.ErrUnauthorized
	}
	if !a.Has(domain.RoleCustomer) || a.IsAdmin() {
		return nil, domain.ErrForbidden // admin accounts stay separate
	}
	u, err := s.r.Users.Get(ctx, a.UserID)
	if err != nil {
		return nil, err
	}
	if existing, err := s.r.ShopByOwner(ctx, u.ID); err == nil {
		// idempotent repeat: make sure the role is there, return the same shop
		if !u.HasRole(domain.RoleFlorist) || u.ShopID == "" {
			_ = s.r.Users.Update(ctx, u.ID, bson.M{"$addToSet": bson.M{"roles": domain.RoleFlorist}, "$set": bson.M{"shopId": existing.ID}})
			u, _ = s.r.Users.Get(ctx, u.ID)
		}
		t, err := s.issueTokens(ctx, u, false, a.IP, a.UA)
		if err != nil {
			return nil, err
		}
		return &BecomeSellerResult{Shop: s.shopView(existing, a), User: s.userView(u), Tokens: t, AlreadySeller: true}, nil
	}

	fe := fieldErrs{}
	name := clean(in.ShopName, 80)
	if name == "" {
		fe.add("shopName", "required")
	}
	addr := clean(in.Address, 200)
	if addr == "" {
		fe.add("address", "required")
	}
	city := clean(in.City, 80)
	if city == "" {
		fe.add("city", "required")
	}
	phone := normPhone(in.Phone)
	if phone == "" {
		phone = u.Phone
	}
	if !validPhone(phone) {
		fe.add("phone", "invalid_phone")
	}
	if !validLocation(in.Location) {
		fe.add("location", "required") // map point (UI-01-07 check)
	}
	hours := validateHours(in.OpeningHours, fe)
	tz := in.TimeZone
	if tz == "" {
		tz = s.Cfg.DefaultTimeZone
	}
	if _, err := time.LoadLocation(tz); err != nil {
		fe.add("timeZone", "invalid")
	}
	if len(in.Documents) == 0 {
		fe.add("documents", "required")
	}
	if !in.AcceptTerms {
		fe.add("acceptTerms", "required")
	}
	if err := fe.err(); err != nil {
		return nil, err
	}
	ids := make([]string, len(in.Documents))
	for i, d := range in.Documents {
		ids[i] = d.FileID
		if !docTypes[d.Type] {
			return nil, domain.Validation(map[string]string{"documents": "invalid_type"})
		}
	}
	files, err := s.ownedFiles(ctx, a, ids, domain.FileDocument)
	if err != nil {
		return nil, err
	}
	logoKey := ""
	if in.LogoFileID != "" {
		lf, err := s.ownedFiles(ctx, a, []string{in.LogoFileID}, domain.FileShopImage)
		if err != nil {
			return nil, err
		}
		logoKey = lf[0].Key
	}

	now := s.now()
	shop := domain.Shop{ID: repository.NewID(), OwnerID: u.ID, Name: name, Description: clean(in.Description, 1000), Address: addr, City: city,
		Phone: phone, LogoKey: logoKey, PhotoKeys: []string{}, OpeningHours: hours, TimeZone: tz, Location: in.Location,
		Status: domain.ShopActive, CreatedAt: now, UpdatedAt: now}
	docs := make([]domain.Document, len(files))
	for i, f := range files {
		docs[i] = domain.Document{FileID: f.ID, Name: f.Name, Type: in.Documents[i].Type, AddedAt: now}
	}
	ver := domain.FloristVerification{ID: repository.NewID(), FloristID: u.ID, ShopID: shop.ID, Documents: docs, Status: domain.VerificationPending, CreatedAt: now, UpdatedAt: now}

	err = s.r.Store.WithTx(ctx, func(ctx context.Context) error {
		if err := s.r.Shops.Insert(ctx, &shop); err != nil {
			return err
		}
		if err := s.r.Verifications.Insert(ctx, &ver); err != nil {
			return err
		}
		// same user id: roles customer + florist (ADR-15); the role is granted only here
		return s.r.Users.Update(ctx, u.ID, bson.M{"$addToSet": bson.M{"roles": domain.RoleFlorist}, "$set": bson.M{"shopId": shop.ID, "updatedAt": now}})
	})
	if err != nil {
		if repository.IsDuplicate(err) { // concurrent duplicate request
			return s.BecomeSeller(ctx, a, in)
		}
		return nil, err // US-B27 #4: on failure no florist rights are granted
	}
	u, err = s.r.Users.Get(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	// FR-1.3: admins are told about seller activation, not about ordinary sign-ups
	s.notifyAdmins(ctx, domain.PermVerifications, NSellerOnboarded, "New shop opened", name+" is live. Documents are waiting for review.", map[string]string{"shopId": shop.ID, "verificationId": ver.ID})
	s.notify(ctx, u.ID, NSellerOnboarded, "Your shop is live", "Admins will review your documents later.", map[string]string{"shopId": shop.ID})
	t, err := s.issueTokens(ctx, u, false, a.IP, a.UA)
	if err != nil {
		return nil, err
	}
	a.Roles, a.ShopID = u.Roles, shop.ID
	return &BecomeSellerResult{Shop: s.shopView(&shop, a), User: s.userView(u), Tokens: t}, nil
}

// ---------- seller's own verification (US-S8) ----------

type VerificationView struct {
	ID         string         `json:"id"`
	ShopID     string         `json:"shopId"`
	FloristID  string         `json:"floristId"`
	Status     string         `json:"status"`
	Decision   string         `json:"decision,omitempty"`
	Documents  []DocumentView `json:"documents"`
	ReviewedAt *time.Time     `json:"reviewedAt,omitempty"`
	CreatedAt  time.Time      `json:"createdAt"`
	UpdatedAt  time.Time      `json:"updatedAt"`
}

type DocumentView struct {
	FileID  string    `json:"fileId"`
	Name    string    `json:"name"`
	Type    string    `json:"type"`
	URL     string    `json:"url"` // short-lived signed link
	AddedAt time.Time `json:"addedAt"`
}

func (s *Service) verificationView(ctx context.Context, v *domain.FloristVerification) VerificationView {
	out := VerificationView{ID: v.ID, ShopID: v.ShopID, FloristID: v.FloristID, Status: v.Status, Decision: v.Decision, ReviewedAt: v.ReviewedAt, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt, Documents: []DocumentView{}}
	for _, d := range v.Documents {
		dv := DocumentView{FileID: d.FileID, Name: d.Name, Type: d.Type, AddedAt: d.AddedAt}
		if f, err := s.r.Files.Get(ctx, d.FileID); err == nil {
			dv.URL = s.privateURL(f.Key)
		}
		out.Documents = append(out.Documents, dv)
	}
	return out
}

func (s *Service) MyVerification(ctx context.Context, a *Actor) (*VerificationView, error) {
	if err := requireFlorist(a); err != nil {
		return nil, err
	}
	v, err := s.r.Verifications.FindOne(ctx, bson.M{"shopId": a.ShopID})
	if err != nil {
		return nil, err
	}
	vv := s.verificationView(ctx, v)
	return &vv, nil
}

// AddVerificationDocuments answers an admin's request for more information (US-S8, proposal).
// The shop keeps working; the verification goes back to pending.
func (s *Service) AddVerificationDocuments(ctx context.Context, a *Actor, docs []DocumentInput) (*VerificationView, error) {
	if err := requireFlorist(a); err != nil {
		return nil, err
	}
	v, err := s.r.Verifications.FindOne(ctx, bson.M{"shopId": a.ShopID})
	if err != nil {
		return nil, err
	}
	if len(docs) == 0 || len(v.Documents)+len(docs) > 20 {
		return nil, domain.Validation(map[string]string{"documents": "invalid_count"})
	}
	ids := make([]string, len(docs))
	for i, d := range docs {
		if !docTypes[d.Type] {
			return nil, domain.Validation(map[string]string{"documents": "invalid_type"})
		}
		ids[i] = d.FileID
	}
	files, err := s.ownedFiles(ctx, a, ids, domain.FileDocument)
	if err != nil {
		return nil, err
	}
	now := s.now()
	add := make([]domain.Document, len(files))
	for i, f := range files {
		add[i] = domain.Document{FileID: f.ID, Name: f.Name, Type: docs[i].Type, AddedAt: now}
	}
	set := bson.M{"updatedAt": now}
	if v.Status == domain.VerificationInfoRequested || v.Status == domain.VerificationRejected {
		set["status"] = domain.VerificationPending
	}
	if err := s.r.Verifications.Update(ctx, v.ID, bson.M{"$push": bson.M{"documents": bson.M{"$each": add}}, "$set": set}); err != nil {
		return nil, err
	}
	s.notifyAdmins(ctx, domain.PermVerifications, NSellerOnboarded, "Documents updated", "A florist uploaded new verification documents.", map[string]string{"verificationId": v.ID, "shopId": v.ShopID})
	return s.MyVerification(ctx, a)
}

// docTypeLabel is used in admin texts.
func docTypeLabel(t string) string { return strings.ReplaceAll(t, "_", " ") }
