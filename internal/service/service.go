// Package service is the application layer (SAD §4.2): one file per business module.
// Every rule that the documents require the backend to enforce — roles, ownership,
// own-shop purchase ban, status transitions, idempotency — is enforced here, never
// trusted from the client (SAD §1.3).
package service

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Abdu1az1z01/flower_market_backend/internal/adapters"
	"github.com/Abdu1az1z01/flower_market_backend/internal/config"
	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/repository"
	"github.com/Abdu1az1z01/flower_market_backend/internal/security"
)

// Deps are the external pieces every module may use.
type Deps struct {
	Cfg      config.Config
	Repos    *repository.Repos
	Log      *slog.Logger
	Payments adapters.Payments
	Delivery adapters.Delivery
	Maps     adapters.Maps
	Push     adapters.Push
	Mailer   adapters.Mailer
	Storage  adapters.Storage
	FX       adapters.FX
	JWT      *security.JWT
	Cipher   *security.Cipher
	Signer   *security.URLSigner
	Now      func() time.Time
}

// Service is the whole application layer.
type Service struct {
	Deps
	r *repository.Repos
}

func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = func() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
	}
	return &Service{Deps: d, r: d.Repos}
}

func (s *Service) now() time.Time { return s.Now().UTC().Truncate(time.Millisecond) }

// Actor is the authenticated caller, built from the database on every request (roles
// are never taken from the client or from a UI mode switch — NFR-2.2, SAD §7).
type Actor struct {
	UserID string
	Email  string
	Name   string
	Roles  []string
	ShopID string
	MFA    bool
	Perms  map[string]bool
	IP     string
	UA     string
}

func (a *Actor) Has(role string) bool {
	if a == nil {
		return false
	}
	for _, r := range a.Roles {
		if r == role {
			return true
		}
	}
	return false
}

func (a *Actor) IsSuperAdmin() bool { return a.Has(domain.RoleSuperAdmin) }
func (a *Actor) IsAdmin() bool      { return a.Has(domain.RoleAdmin) || a.IsSuperAdmin() }

// CanShop: Customer (and therefore Florist, who keeps the Customer role) may shop; admins can't.
func (a *Actor) CanShop() bool { return a != nil && a.Has(domain.RoleCustomer) && !a.IsAdmin() }

// Can checks an admin permission; Super Admin has all permissions (FR-1.6).
func (a *Actor) Can(perm string) bool {
	if a == nil || !a.IsAdmin() || !a.MFA {
		return false
	}
	return a.IsSuperAdmin() || a.Perms[perm]
}

func requireShopper(a *Actor) error {
	if a == nil {
		return domain.ErrUnauthorized
	}
	if !a.CanShop() {
		return domain.ErrForbidden
	}
	return nil
}

func requireFlorist(a *Actor) error {
	if a == nil {
		return domain.ErrUnauthorized
	}
	if !a.Has(domain.RoleFlorist) || a.ShopID == "" {
		return domain.ErrForbidden
	}
	return nil
}

func requirePerm(a *Actor, perm string) error {
	if a == nil {
		return domain.ErrUnauthorized
	}
	if !a.Can(perm) {
		return domain.ErrForbidden
	}
	return nil
}

// ---------- validation helpers ----------

type fieldErrs map[string]string

func (f fieldErrs) add(field, code string) {
	if _, ok := f[field]; !ok {
		f[field] = code
	}
}

func (f fieldErrs) err() error {
	if len(f) == 0 {
		return nil
	}
	return domain.Validation(f)
}

func normEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

func validEmail(e string) bool {
	if len(e) > 254 {
		return false
	}
	a, err := mail.ParseAddress(e)
	return err == nil && a.Address == e && strings.Contains(e, ".")
}

var phoneRe = regexp.MustCompile(`^\+?[0-9]{7,15}$`)

// normPhone strips spaces, dashes and brackets: "+7 (999) 123-45-67" → "+79991234567".
func normPhone(p string) string {
	var b strings.Builder
	for i, r := range strings.TrimSpace(p) {
		if unicode.IsDigit(r) || (r == '+' && i == 0) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func validPhone(p string) bool { return phoneRe.MatchString(p) }

// validPassword: at least 8 characters with letters and digits.
func validPassword(pw string) bool {
	if len(pw) < 8 || len(pw) > 128 {
		return false
	}
	var l, d bool
	for _, r := range pw {
		if unicode.IsLetter(r) {
			l = true
		}
		if unicode.IsDigit(r) {
			d = true
		}
	}
	return l && d
}

func clean(s string, max int) string {
	s = strings.TrimSpace(s)
	if len([]rune(s)) > max {
		s = string([]rune(s)[:max])
	}
	return s
}

func cleanList(in []string, maxItems, maxLen int) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, v := range in {
		v = strings.ToLower(clean(v, maxLen))
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
		if len(out) == maxItems {
			break
		}
	}
	return out
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// number builds human friendly ids: FS-20261224-4821.
func (s *Service) number(prefix string) string {
	return fmt.Sprintf("%s-%s-%04d", prefix, s.now().Format("060102"), rand.IntN(10000))
}

// ---------- audit & security log ----------

// audit records an admin action (FR-9.3, SAD §7). Append-only by design.
func (s *Service) audit(ctx context.Context, a *Actor, action, targetType, targetID string, details map[string]string) {
	if details == nil {
		details = map[string]string{}
	}
	entry := domain.AuditLog{ID: repository.NewID(), Action: action, TargetType: targetType, TargetID: targetID, Details: details, CreatedAt: s.now()}
	if a != nil {
		entry.AdminID, entry.AdminEmail = a.UserID, a.Email
	}
	if err := s.r.Audit.Insert(ctx, &entry); err != nil {
		s.Log.Error("audit log write failed", "err", err, "action", action)
	}
}

func (s *Service) securityEvent(ctx context.Context, userID, email, typ, ip, details string) {
	ev := domain.SecurityEvent{ID: repository.NewID(), UserID: userID, Email: email, Type: typ, IP: ip, Details: details, CreatedAt: s.now()}
	if err := s.r.Security.Insert(ctx, &ev); err != nil {
		s.Log.Error("security log write failed", "err", err)
	}
	s.Log.Info("security event", "type", typ, "user", userID, "ip", ip)
}

// ---------- notifications (FR-9.1/9.2) ----------

// Notification types, translated by the clients.
const (
	NOrderPlaced          = "order_placed"
	NOrderStatus          = "order_status"
	NOrderCancelled       = "order_cancelled"
	NPaymentPaid          = "payment_paid"
	NPaymentFailed        = "payment_failed"
	NRefund               = "refund"
	NDecisionRequired     = "decision_required"
	NNewSuborder          = "new_suborder"
	NSuborderCancelled    = "suborder_cancelled"
	NCustomRequest        = "custom_request"
	NCustomOffer          = "custom_offer"
	NCustomOfferAnswer    = "custom_offer_answer"
	NChatMessage          = "chat_message"
	NSellerOnboarded      = "seller_onboarded"
	NVerificationDecision = "verification_decision"
	NReport               = "report"
	NAppeal               = "appeal"
	NAppealDecision       = "appeal_decision"
	NSecurity             = "security"
	NShopStatus           = "shop_status"
	NProductModerated     = "product_moderated"
)

// notify stores an in-app notification and sends push to the user's devices.
// It never fails the business operation.
func (s *Service) notify(ctx context.Context, userID, typ, title, body string, data map[string]string) {
	if userID == "" {
		return
	}
	if data == nil {
		data = map[string]string{}
	}
	n := domain.Notification{ID: repository.NewID(), RecipientID: userID, Type: typ, Title: title, Body: body, Data: data, CreatedAt: s.now()}
	if err := s.r.Notifications.Insert(ctx, &n); err != nil {
		s.Log.Error("notification write failed", "err", err)
		return
	}
	u, err := s.r.Users.Get(ctx, userID)
	if err != nil || (!u.Preferences.Notifications.Push && !u.IsAdmin()) {
		return
	}
	toks, err := s.r.DeviceTokens.List(ctx, bson.M{"userId": userID}, dsNone)
	if err != nil || len(toks) == 0 {
		return
	}
	tokens := make([]string, len(toks))
	for i, t := range toks {
		tokens[i] = t.Token
	}
	data["type"] = typ
	if err := s.Push.Send(ctx, adapters.PushMessage{Tokens: tokens, Title: title, Body: body, Data: data}); err != nil {
		s.Log.Warn("push send failed", "err", err)
	}
}

// notifyAdmins informs every admin allowed to handle perm (FR-9.2).
func (s *Service) notifyAdmins(ctx context.Context, perm, typ, title, body string, data map[string]string) {
	ids, err := s.r.AdminsWithPermission(ctx, perm)
	if err != nil {
		s.Log.Error("admin lookup failed", "err", err)
		return
	}
	for _, id := range ids {
		d := map[string]string{}
		for k, v := range data {
			d[k] = v
		}
		s.notify(ctx, id, typ, title, body, d)
	}
}

func fullName(u *domain.User) string { return strings.TrimSpace(u.FirstName + " " + u.LastName) }

// money formats minor units for notification texts.
func money(v int64, cur string) string { return fmt.Sprintf("%s %d.%02d", cur, v/100, v%100) }
