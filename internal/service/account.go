package service

import (
	"context"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/repository"
	"github.com/Abdu1az1z01/flower_market_backend/internal/security"
)

// ---------- User & profile module (FR-2.6, US-B12, US-B26, US-S10) ----------

func (s *Service) Me(ctx context.Context, a *Actor) (*UserView, error) {
	u, err := s.r.Users.Get(ctx, a.UserID)
	if err != nil {
		return nil, err
	}
	v := s.userView(u)
	if u.IsAdmin() {
		v.Permissions = s.permissionsOf(ctx, u)
	}
	return &v, nil
}

type ProfileInput struct {
	FirstName     *string                   `json:"firstName"`
	LastName      *string                   `json:"lastName"`
	Email         *string                   `json:"email"`
	Phone         *string                   `json:"phone"`
	PhotoFileID   *string                   `json:"photoFileId"`
	BirthDate     *string                   `json:"birthDate"` // YYYY-MM-DD or ""
	Language      *string                   `json:"language"`
	Currency      *string                   `json:"currency"`
	Notifications *domain.NotificationPrefs `json:"notifications"`
	Flowers       []string                  `json:"flowers"`
	Occasions     []string                  `json:"occasions"`
}

var supportedCurrencies = map[string]bool{"USD": true, "EUR": true, "RUB": true, "KZT": true, "UZS": true, "HUF": true, "GBP": true}

func (s *Service) UpdateProfile(ctx context.Context, a *Actor, in ProfileInput) (*UserView, error) {
	u, err := s.r.Users.Get(ctx, a.UserID)
	if err != nil {
		return nil, err
	}
	fe := fieldErrs{}
	set := bson.M{"updatedAt": s.now()}
	unset := bson.M{}
	if in.FirstName != nil {
		if v := clean(*in.FirstName, 60); v == "" {
			fe.add("firstName", "required")
		} else {
			set["firstName"] = v
		}
	}
	if in.LastName != nil {
		if v := clean(*in.LastName, 60); v == "" {
			fe.add("lastName", "required")
		} else {
			set["lastName"] = v
		}
	}
	if in.Email != nil {
		e := normEmail(*in.Email)
		if !validEmail(e) {
			fe.add("email", "invalid_email")
		} else if e != u.Email {
			if _, err := s.r.UserByEmail(ctx, e); err == nil {
				return nil, domain.ErrEmailTaken
			}
			set["email"] = e
		}
	}
	if in.Phone != nil {
		p := normPhone(*in.Phone)
		if !validPhone(p) {
			fe.add("phone", "invalid_phone")
		} else if p != u.Phone {
			if _, err := s.r.Users.FindOne(ctx, bson.M{"phone": p}); err == nil {
				return nil, domain.ErrPhoneTaken
			}
			set["phone"] = p
		}
	}
	if in.PhotoFileID != nil {
		if *in.PhotoFileID == "" {
			unset["photoKey"] = ""
		} else {
			files, err := s.ownedFiles(ctx, a, []string{*in.PhotoFileID}, domain.FileAvatar)
			if err != nil {
				return nil, err
			}
			set["photoKey"] = files[0].Key
		}
	}
	if in.BirthDate != nil {
		if *in.BirthDate == "" {
			unset["birthDate"] = ""
		} else if d, err := time.Parse("2006-01-02", *in.BirthDate); err != nil || d.After(s.now()) || d.Year() < 1900 {
			fe.add("birthDate", "invalid_date")
		} else {
			set["birthDate"] = d
		}
	}
	if in.Language != nil {
		if *in.Language != "en" && *in.Language != "ru" { // FR-2.7: EN and RU
			fe.add("language", "unsupported")
		} else {
			set["preferences.language"] = *in.Language
		}
	}
	if in.Currency != nil {
		c := strings.ToUpper(*in.Currency)
		if !supportedCurrencies[c] {
			fe.add("currency", "unsupported")
		} else {
			set["preferences.currency"] = c
		}
	}
	if in.Notifications != nil {
		set["preferences.notifications"] = *in.Notifications
	}
	if in.Flowers != nil {
		set["preferences.flowers"] = cleanList(in.Flowers, 20, 40)
	}
	if in.Occasions != nil {
		set["preferences.occasions"] = cleanList(in.Occasions, 20, 40)
	}
	if err := fe.err(); err != nil {
		return nil, err
	}
	upd := bson.M{"$set": set}
	if len(unset) > 0 {
		upd["$unset"] = unset
	}
	if err := s.r.Users.Update(ctx, u.ID, upd); err != nil {
		if repository.IsDuplicate(err) {
			return nil, domain.ErrConflict
		}
		return nil, err
	}
	return s.Me(ctx, a)
}

func (s *Service) ChangePassword(ctx context.Context, a *Actor, current, next string) error {
	u, err := s.r.Users.Get(ctx, a.UserID)
	if err != nil {
		return err
	}
	if !security.CheckPassword(u.PasswordHash, current) {
		return domain.ErrBadCredentials
	}
	if !validPassword(next) {
		return domain.Validation(map[string]string{"newPassword": "weak_password"})
	}
	hash, err := security.HashPassword(next)
	if err != nil {
		return err
	}
	return s.r.Users.Update(ctx, u.ID, bson.M{"$set": bson.M{"passwordHash": hash, "updatedAt": s.now()}})
}

// ---------- saved addresses ----------

type AddressInput struct {
	Label     string   `json:"label"`
	Line1     string   `json:"line1"`
	Line2     string   `json:"line2"`
	City      string   `json:"city"`
	Region    string   `json:"region"`
	Postcode  string   `json:"postcode"`
	Country   string   `json:"country"`
	Lat       *float64 `json:"lat"`
	Lng       *float64 `json:"lng"`
	IsDefault bool     `json:"isDefault"`
}

func (in AddressInput) toAddress(id string) (domain.Address, error) {
	fe := fieldErrs{}
	a := domain.Address{ID: id, Label: clean(in.Label, 40), Line1: clean(in.Line1, 160), Line2: clean(in.Line2, 120), City: clean(in.City, 80),
		Region: clean(in.Region, 80), Postcode: clean(in.Postcode, 20), Country: clean(in.Country, 60), Lat: in.Lat, Lng: in.Lng, IsDefault: in.IsDefault}
	if a.Line1 == "" {
		fe.add("line1", "required")
	}
	if a.City == "" {
		fe.add("city", "required")
	}
	if (a.Lat == nil) != (a.Lng == nil) || (a.Lat != nil && (*a.Lat < -90 || *a.Lat > 90 || *a.Lng < -180 || *a.Lng > 180)) {
		fe.add("lat", "invalid_coordinates")
	}
	if a.Label == "" {
		a.Label = "Home"
	}
	return a, fe.err()
}

func (s *Service) AddAddress(ctx context.Context, a *Actor, in AddressInput) (*UserView, error) {
	addr, err := in.toAddress(repository.NewID())
	if err != nil {
		return nil, err
	}
	u, err := s.r.Users.Get(ctx, a.UserID)
	if err != nil {
		return nil, err
	}
	if len(u.Addresses) >= 10 {
		return nil, domain.Validation(map[string]string{"addresses": "too_many"})
	}
	if len(u.Addresses) == 0 {
		addr.IsDefault = true
	}
	list := append(u.Addresses, addr)
	if addr.IsDefault {
		for i := range list[:len(list)-1] {
			list[i].IsDefault = false
		}
	}
	if err := s.r.Users.Update(ctx, u.ID, bson.M{"$set": bson.M{"addresses": list, "updatedAt": s.now()}}); err != nil {
		return nil, err
	}
	return s.Me(ctx, a)
}

func (s *Service) UpdateAddress(ctx context.Context, a *Actor, id string, in AddressInput) (*UserView, error) {
	u, err := s.r.Users.Get(ctx, a.UserID)
	if err != nil {
		return nil, err
	}
	addr, err := in.toAddress(id)
	if err != nil {
		return nil, err
	}
	found := false
	for i := range u.Addresses {
		if u.Addresses[i].ID == id {
			u.Addresses[i] = addr
			found = true
		} else if addr.IsDefault {
			u.Addresses[i].IsDefault = false
		}
	}
	if !found {
		return nil, domain.ErrNotFound
	}
	if err := s.r.Users.Update(ctx, u.ID, bson.M{"$set": bson.M{"addresses": u.Addresses, "updatedAt": s.now()}}); err != nil {
		return nil, err
	}
	return s.Me(ctx, a)
}

func (s *Service) DeleteAddress(ctx context.Context, a *Actor, id string) (*UserView, error) {
	u, err := s.r.Users.Get(ctx, a.UserID)
	if err != nil {
		return nil, err
	}
	kept := []domain.Address{}
	wasDefault := false
	for _, ad := range u.Addresses {
		if ad.ID == id {
			wasDefault = ad.IsDefault
			continue
		}
		kept = append(kept, ad)
	}
	if len(kept) == len(u.Addresses) {
		return nil, domain.ErrNotFound
	}
	if wasDefault && len(kept) > 0 {
		kept[0].IsDefault = true
	}
	if err := s.r.Users.Update(ctx, u.ID, bson.M{"$set": bson.M{"addresses": kept, "updatedAt": s.now()}}); err != nil {
		return nil, err
	}
	return s.Me(ctx, a)
}

// DeleteAccount removes or anonymises personal data while keeping the order, payment and
// refund records that accounting needs (FR-9.4, FR-9.5). The shop and its products leave
// the marketplace. Deletion with unfinished orders is a TBD-11 edge case: we refuse it
// until those orders are finished or cancelled.
func (s *Service) DeleteAccount(ctx context.Context, a *Actor, password string) error {
	u, err := s.r.Users.Get(ctx, a.UserID)
	if err != nil {
		return err
	}
	if u.IsAdmin() {
		return domain.ErrForbidden // admin deactivation is TBD (FR-1.5)
	}
	if !security.CheckPassword(u.PasswordHash, password) {
		return domain.ErrBadCredentials
	}
	open := bson.M{"$nin": bson.A{domain.OrderDelivered, domain.OrderCancelled}}
	if n, _ := s.r.Orders.Count(ctx, bson.M{"customerId": u.ID, "status": open}); n > 0 {
		return domain.Errf(409, "active_orders", "Finish or cancel your active orders before deleting the account")
	}
	if u.ShopID != "" {
		if n, _ := s.r.Suborders.Count(ctx, bson.M{"shopId": u.ShopID, "visibleToSeller": true, "status": bson.M{"$nin": bson.A{domain.SubCompleted, domain.SubCancelled}}}); n > 0 {
			return domain.Errf(409, "active_sales", "Finish or cancel your shop's active orders before deleting the account")
		}
	}
	now := s.now()
	return s.r.Store.WithTx(ctx, func(ctx context.Context) error {
		anon := bson.M{
			"email": "deleted+" + u.ID + "@deleted.invalid", "firstName": "Deleted", "lastName": "user",
			"passwordHash": "", "status": domain.UserDeleted, "addresses": []domain.Address{}, "deletedAt": now, "updatedAt": now,
			"recentViews": []string{}, "preferences.flowers": []string{}, "preferences.occasions": []string{},
		}
		if err := s.r.Users.Update(ctx, u.ID, bson.M{"$set": anon, "$unset": bson.M{"phone": "", "photoKey": "", "birthDate": "", "totpSecretEnc": ""}, "$inc": bson.M{"tokenVersion": 1}}); err != nil {
			return err
		}
		_, _ = s.r.Sessions.UpdateMany(ctx, bson.M{"userId": u.ID, "revokedAt": nil}, bson.M{"$set": bson.M{"revokedAt": now}})
		_, _ = s.r.Carts.Delete(ctx, bson.M{"customerId": u.ID})
		_, _ = s.r.Favorites.Delete(ctx, bson.M{"customerId": u.ID})
		_, _ = s.r.DeviceTokens.Delete(ctx, bson.M{"userId": u.ID})
		// recipient names/phones in old orders are personal data → anonymise; totals stay
		_, _ = s.r.Orders.UpdateMany(ctx, bson.M{"customerId": u.ID}, bson.M{"$set": bson.M{"recipient": domain.Recipient{Name: "Deleted", Phone: ""}, "cardMessage": "", "comment": ""}, "$unset": bson.M{"address": ""}})
		_, _ = s.r.Reviews.UpdateMany(ctx, bson.M{"customerId": u.ID}, bson.M{"$set": bson.M{"authorName": "Deleted user"}})
		if u.ShopID != "" {
			if err := s.r.Shops.Update(ctx, u.ShopID, bson.M{"$set": bson.M{"status": domain.ShopClosed, "phone": "", "updatedAt": now}}); err != nil {
				return err
			}
			_, _ = s.r.Products.UpdateMany(ctx, bson.M{"shopId": u.ShopID}, bson.M{"$set": bson.M{"shopStatus": domain.ShopClosed, "updatedAt": now}})
		}
		s.securityEvent(ctx, u.ID, "", "account_deleted", a.IP, "")
		return nil
	})
}
