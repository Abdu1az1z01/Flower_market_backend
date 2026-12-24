// Package seed loads demo data for local development and reviews (SEED_DEMO=true or
// `go run ./cmd/seed-demo`). It mirrors the accounts used by the web prototype.
package seed

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/repository"
	"github.com/Abdu1az1z01/flower_market_backend/internal/security"
	"github.com/Abdu1az1z01/flower_market_backend/internal/service"
)

// DemoTOTPSecret is the authenticator secret of the demo admins (add it to any
// authenticator app). Never use demo data in production.
const DemoTOTPSecret = "FLORISTDEMOADMINTWOFACTORKEY2345"

const DemoPassword = "Flowers123"
const DemoAdminPassword = "Admin12345"

type shopSeed struct {
	ownerEmail, first, last, name, desc, address string
	lat, lng                                     float64
	tint                                         color.RGBA
}

var shops = []shopSeed{
	{"irina@bloom.example", "Irina", "Sokolova", "Bloom Studio", "Hand-tied seasonal bouquets. Peonies are our thing.", "Arbat St 12", 55.7520, 37.5930, color.RGBA{0xF2, 0xC4, 0xCE, 255}},
	{"max@petal.example", "Max", "Orlov", "Petal & Stem", "Classic roses and modern wraps.", "Pokrovka St 8", 55.7585, 37.6460, color.RGBA{0xE8, 0x9B, 0xA4, 255}},
	{"olga@verde.example", "Olga", "Belova", "Verde", "Calm whites and greens, sustainable wraps.", "Patriarshy Ln 3", 55.7638, 37.5920, color.RGBA{0xC9, 0xDE, 0xCF, 255}},
	{"dina@rosehill.example", "Dina", "Karimova", "Rose Hill", "Big statement bouquets for big days.", "Lenina Ave 40", 55.7060, 37.5850, color.RGBA{0xF6, 0xD6, 0xA8, 255}},
}

type productSeed struct {
	shop        int
	name, desc  string
	cat         string
	flowers     []string
	colors      []string
	occasions   []string
	discount    int
	prices      [3]int64 // S M L (0 = no size)
	outOfStockL bool
}

var products = []productSeed{
	{0, "Pink Peony Cloud", "15 pink peonies and garden roses, hand-tied and wrapped in kraft paper.", "Peonies", []string{"peony", "rose"}, []string{"pink"}, []string{"birthday", "anniversary"}, 0, [3]int64{5900, 7900, 9900}, true},
	{0, "Blush Peony Box", "Peonies arranged in a round hat box.", "Box arrangements", []string{"peony"}, []string{"pink", "white"}, []string{"anniversary", "thank you"}, 10, [3]int64{6900, 8900, 0}, false},
	{0, "Spring Mix", "A bright mix of whatever is best this week.", "Seasonal", []string{"tulip", "ranunculus", "freesia"}, []string{"yellow", "pink"}, []string{"just because"}, 0, [3]int64{3900, 4900, 0}, false},
	{1, "Midnight Roses", "Deep red roses in black paper with a satin ribbon.", "Roses", []string{"rose"}, []string{"red"}, []string{"anniversary", "love"}, 0, [3]int64{6500, 8500, 12000}, false},
	{1, "Red Classic 25", "Twenty-five long-stem red roses.", "Roses", []string{"rose"}, []string{"red"}, []string{"anniversary", "love"}, 15, [3]int64{0, 9900, 0}, false},
	{1, "Coral Tulip Wrap", "Fifteen coral tulips in a paper wrap.", "Tulips", []string{"tulip"}, []string{"coral"}, []string{"birthday", "thank you"}, 0, [3]int64{3500, 4500, 0}, false},
	{2, "White Lily Calm", "White lilies and eucalyptus.", "Lilies", []string{"lily", "eucalyptus"}, []string{"white", "green"}, []string{"sympathy", "thank you"}, 0, [3]int64{4500, 5900, 0}, false},
	{2, "Pastel Tulip Garden", "Coral and white tulips wrapped in cream paper.", "Tulips", []string{"tulip"}, []string{"white", "coral"}, []string{"birthday", "just because"}, 5, [3]int64{3900, 4900, 6400}, false},
	{3, "Velvet Rose Dome", "Fifty roses in a dome shape for big moments.", "Roses", []string{"rose"}, []string{"red", "pink"}, []string{"anniversary", "wedding"}, 0, [3]int64{0, 14900, 19900}, false},
	{3, "Sunny Wild Mix", "Sunflowers, ranunculus and field flowers.", "Mixed", []string{"sunflower", "ranunculus"}, []string{"yellow"}, []string{"birthday", "just because"}, 0, [3]int64{4200, 5600, 0}, false},
}

var categories = []struct{ en, ru string }{
	{"Bouquets", "Букеты"}, {"Roses", "Розы"}, {"Peonies", "Пионы"}, {"Tulips", "Тюльпаны"}, {"Lilies", "Лилии"},
	{"Mixed", "Сборные"}, {"Seasonal", "Сезонные"}, {"Box arrangements", "Композиции в коробке"},
}

// flowerPNG draws a simple pastel bouquet illustration so demo products have images.
func flowerPNG(tint color.RGBA, seed int) []byte {
	const w, h = 480, 600
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{0xFB, 0xF7, 0xF4, 255}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, bg)
		}
	}
	disc := func(cx, cy, r float64, c color.RGBA) {
		for y := int(cy - r); y <= int(cy+r); y++ {
			for x := int(cx - r); x <= int(cx+r); x++ {
				if (float64(x)-cx)*(float64(x)-cx)+(float64(y)-cy)*(float64(y)-cy) <= r*r && x >= 0 && y >= 0 && x < w && y < h {
					img.Set(x, y, c)
				}
			}
		}
	}
	stem := color.RGBA{0x24, 0x46, 0x3A, 255}
	for i := -2; i <= 2; i++ {
		for t := 0.0; t < 1; t += 0.002 {
			x := 240 + float64(i)*30*(1-t)
			y := 300 + t*260
			disc(x, y, 3, stem)
		}
	}
	wrap := color.RGBA{0xEF, 0xE4, 0xDE, 255}
	for y := 380; y < 560; y++ {
		half := 40 + (560-y)*2/3
		for x := 240 - half; x < 240+half; x++ {
			img.Set(x, y, wrap)
		}
	}
	for k := 0; k < 7; k++ {
		a := float64(k)/7*2*math.Pi + float64(seed)
		cx, cy := 240+math.Cos(a)*85, 250+math.Sin(a)*70
		dark := color.RGBA{uint8(float64(tint.R) * 0.85), uint8(float64(tint.G) * 0.85), uint8(float64(tint.B) * 0.85), 255}
		disc(cx, cy, 58, tint)
		disc(cx, cy, 30, dark)
	}
	disc(240, 250, 62, tint)
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// Demo inserts the demo data once (it does nothing if the demo customer exists).
func Demo(ctx context.Context, svc *service.Service) error {
	r := svc.Repos
	if _, err := r.UserByEmail(ctx, "anna@example.com"); err == nil {
		svc.Log.Info("demo data already present")
		return nil
	}
	now := repository.Now()
	hash, err := security.HashPassword(DemoPassword)
	if err != nil {
		return err
	}
	prefs := domain.Preferences{Language: "en", Currency: svc.Cfg.BaseCurrency, Notifications: domain.NotificationPrefs{Orders: true, Chat: true, Payments: true, Push: true}}

	// super admin + one moderator, both with the demo authenticator secret
	adminHash, _ := security.HashPassword(DemoAdminPassword)
	enc := svc.Cipher.Encrypt(DemoTOTPSecret)
	super := domain.User{ID: repository.NewID(), Email: "admin@flowershop.example", PasswordHash: adminHash, FirstName: "Super", LastName: "Admin",
		Roles: []string{domain.RoleSuperAdmin}, Status: domain.UserActive, Addresses: []domain.Address{}, Preferences: prefs,
		TOTPSecretEnc: enc, TOTPConfirmed: true, CreatedBy: "setup", CreatedAt: now, UpdatedAt: now}
	if n, _ := r.Users.Count(ctx, bson.M{"roles": domain.RoleSuperAdmin}); n == 0 {
		if err := r.Users.Insert(ctx, &super); err != nil {
			return err
		}
	}
	mod := domain.User{ID: repository.NewID(), Email: "moderator@flowershop.example", PasswordHash: adminHash, FirstName: "Mia", LastName: "Moderator",
		Roles: []string{domain.RoleAdmin}, Status: domain.UserActive, Addresses: []domain.Address{}, Preferences: prefs,
		TOTPSecretEnc: enc, TOTPConfirmed: true, CreatedBy: super.ID, CreatedAt: now, UpdatedAt: now}
	if err := r.Users.Insert(ctx, &mod); err != nil {
		return err
	}
	_ = r.AdminPerms.Insert(ctx, &domain.AdminPermissions{ID: mod.ID, AdminID: mod.ID, Permissions: []string{domain.PermReports, domain.PermProducts, domain.PermVerifications, domain.PermAppeals}, AssignedBy: super.ID, UpdatedAt: now})

	catID := map[string]string{}
	for _, c := range categories {
		cat := domain.Category{ID: repository.NewID(), Name: c.en, NameRU: c.ru, Active: true, CreatedBy: super.ID, CreatedAt: now, UpdatedAt: now}
		if err := r.Categories.Insert(ctx, &cat); err != nil {
			return err
		}
		catID[c.en] = cat.ID
	}

	lat, lng := 55.7449, 37.6036
	anna := domain.User{ID: repository.NewID(), Email: "anna@example.com", Phone: "+79990000001", PasswordHash: hash, FirstName: "Anna", LastName: "Petrova",
		Roles: []string{domain.RoleCustomer}, Status: domain.UserActive, Preferences: prefs, CreatedAt: now, UpdatedAt: now,
		Addresses: []domain.Address{{ID: repository.NewID(), Label: "Home", Line1: "Tverskaya St 7, apt 12", City: "Moscow", Country: "Russia", Lat: &lat, Lng: &lng, IsDefault: true}}}
	if err := r.Users.Insert(ctx, &anna); err != nil {
		return err
	}

	hours := []domain.OpeningHours{}
	for d := 0; d < 7; d++ {
		hours = append(hours, domain.OpeningHours{Day: d, Open: "09:00", Close: "21:00"})
	}
	shopIDs := make([]string, len(shops))
	shopObjs := make([]domain.Shop, len(shops))
	for i, s := range shops {
		u := domain.User{ID: repository.NewID(), Email: s.ownerEmail, Phone: fmt.Sprintf("+7999000010%d", i), PasswordHash: hash, FirstName: s.first, LastName: s.last,
			Roles: []string{domain.RoleCustomer, domain.RoleFlorist}, Status: domain.UserActive, Addresses: []domain.Address{}, Preferences: prefs, CreatedAt: now, UpdatedAt: now}
		sh := domain.Shop{ID: repository.NewID(), OwnerID: u.ID, Name: s.name, Description: s.desc, Address: s.address, City: "Moscow", Phone: u.Phone,
			PhotoKeys: []string{}, OpeningHours: hours, TimeZone: svc.Cfg.DefaultTimeZone, Location: &domain.GeoPoint{Lat: s.lat, Lng: s.lng},
			Status: domain.ShopActive, CreatedAt: now, UpdatedAt: now}
		u.ShopID = sh.ID
		if err := r.Users.Insert(ctx, &u); err != nil {
			return err
		}
		if err := r.Shops.Insert(ctx, &sh); err != nil {
			return err
		}
		vs := domain.VerificationPending
		if i > 0 {
			vs = domain.VerificationVerified
		}
		_ = r.Verifications.Insert(ctx, &domain.FloristVerification{ID: repository.NewID(), FloristID: u.ID, ShopID: sh.ID, Documents: []domain.Document{}, Status: vs, CreatedAt: now, UpdatedAt: now})
		shopIDs[i], shopObjs[i] = sh.ID, sh
	}

	for i, p := range products {
		sh := shopObjs[p.shop]
		key := fmt.Sprintf("%s/demo/%02d.png", domain.FileProductImage, i)
		if err := svc.Storage.Put(ctx, key, bytes.NewReader(flowerPNG(shops[p.shop].tint, i)), "image/png"); err != nil {
			return err
		}
		var vars []domain.Variant
		for j, name := range []string{"S", "M", "L"} {
			if p.prices[j] == 0 {
				continue
			}
			st := domain.StockIn
			if name == "L" && p.outOfStockL {
				st = domain.StockOut
			}
			vars = append(vars, domain.Variant{ID: repository.NewID(), Name: name, Size: map[string]string{"S": "30 cm", "M": "40 cm", "L": "50 cm"}[name], Price: p.prices[j], StockStatus: st})
		}
		minP := int64(0)
		for _, v := range vars {
			e := domain.EffectivePrice(v.Price, p.discount)
			if minP == 0 || e < minP {
				minP = e
			}
		}
		prod := domain.Product{ID: repository.NewID(), ShopID: sh.ID, OwnerID: sh.OwnerID, Name: p.name, Description: p.desc, CategoryID: catID[p.cat],
			ImageKeys: []string{key}, FlowerTypes: p.flowers, Colors: p.colors, Composition: p.desc, Occasions: p.occasions, PrepTimeMinutes: 60,
			DiscountPercent: p.discount, Variants: vars, Status: domain.ProductPublished, ShopStatus: domain.ShopActive, ShopName: sh.Name, ShopLoc: sh.Location,
			MinPrice: minP, RatingAvg: 4.5 + float64(i%5)/10, RatingCount: 10 + i*7, SoldCount: 100 - i*8, CreatedAt: now, UpdatedAt: now}
		if err := r.Products.Insert(ctx, &prod); err != nil {
			return err
		}
	}
	for _, sh := range shopObjs {
		_ = r.Shops.Update(ctx, sh.ID, bson.M{"$set": bson.M{"ratingAvg": 4.8, "ratingCount": 120}})
	}
	svc.Log.Info("demo data loaded", "customer", "anna@example.com", "florist", "irina@bloom.example", "superadmin", "admin@flowershop.example", "totp_secret", DemoTOTPSecret)
	return nil
}
