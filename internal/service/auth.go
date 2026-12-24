package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Abdu1az1z01/flower_market_backend/internal/adapters"
	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/repository"
	"github.com/Abdu1az1z01/flower_market_backend/internal/security"
)

// ---------- Authentication & account module (SAD §4.2, FR-1.x) ----------

type RegisterInput struct {
	FirstName   string `json:"firstName"`
	LastName    string `json:"lastName"`
	Email       string `json:"email"`
	Phone       string `json:"phone"`
	Password    string `json:"password"`
	Language    string `json:"language"`
	AcceptTerms bool   `json:"acceptTerms"`
	// GuestCart is merged into the new account's cart (FR-2.2).
	GuestCart []CartItemInput `json:"guestCart"`
}

type LoginInput struct {
	Email     string          `json:"email"`
	Password  string          `json:"password"`
	GuestCart []CartItemInput `json:"guestCart"`
}

// Tokens is returned on successful authentication.
type Tokens struct {
	AccessToken      string    `json:"accessToken"`
	AccessExpiresAt  time.Time `json:"accessExpiresAt"`
	RefreshToken     string    `json:"refreshToken"`
	RefreshExpiresAt time.Time `json:"refreshExpiresAt"`
}

// AuthResult: customers/florists get tokens straight away; admins get a 2FA challenge.
type AuthResult struct {
	Tokens *Tokens   `json:"tokens,omitempty"`
	User   *UserView `json:"user,omitempty"`
	// Where the client should go: "marketplace" (customer & florist) or "admin".
	Home string `json:"home,omitempty"`
	// Admin second step (FR-1.7).
	TwoFactorRequired bool   `json:"twoFactorRequired,omitempty"`
	ChallengeToken    string `json:"challengeToken,omitempty"`
	// First admin sign-in: the authenticator must be set up first.
	TwoFactorSetup *TwoFactorSetup `json:"twoFactorSetup,omitempty"`
	CartWarnings   []string        `json:"cartWarnings,omitempty"`
}

type TwoFactorSetup struct {
	Secret     string `json:"secret"`
	OTPAuthURL string `json:"otpauthUrl"`
}

// Register creates a Customer account only — no Buyer/Seller choice (FR-1.1).
func (s *Service) Register(ctx context.Context, in RegisterInput, ip, ua string) (*AuthResult, error) {
	fe := fieldErrs{}
	in.FirstName, in.LastName = clean(in.FirstName, 60), clean(in.LastName, 60)
	email := normEmail(in.Email)
	phone := normPhone(in.Phone)
	if in.FirstName == "" {
		fe.add("firstName", "required")
	}
	if in.LastName == "" {
		fe.add("lastName", "required")
	}
	if !validEmail(email) {
		fe.add("email", "invalid_email")
	}
	if phone == "" {
		fe.add("phone", "required")
	} else if !validPhone(phone) {
		fe.add("phone", "invalid_phone")
	}
	if !validPassword(in.Password) {
		fe.add("password", "weak_password")
	}
	if !in.AcceptTerms {
		fe.add("acceptTerms", "required")
	}
	if err := fe.err(); err != nil {
		return nil, err
	}
	if _, err := s.r.UserByEmail(ctx, email); err == nil {
		return nil, domain.ErrEmailTaken
	}
	if _, err := s.r.Users.FindOne(ctx, bson.M{"phone": phone}); err == nil {
		return nil, domain.ErrPhoneTaken
	}
	hash, err := security.HashPassword(in.Password)
	if err != nil {
		return nil, err
	}
	lang := in.Language
	if lang != "ru" {
		lang = "en"
	}
	now := s.now()
	u := domain.User{ID: repository.NewID(), Email: email, Phone: phone, PasswordHash: hash, FirstName: in.FirstName, LastName: in.LastName,
		Roles: []string{domain.RoleCustomer}, Status: domain.UserActive, Addresses: []domain.Address{},
		Preferences: domain.Preferences{Language: lang, Currency: s.Cfg.BaseCurrency, Notifications: domain.NotificationPrefs{Orders: true, Chat: true, Payments: true, Push: true}},
		CreatedAt:   now, UpdatedAt: now}
	if err := s.r.Users.Insert(ctx, &u); err != nil {
		if repository.IsDuplicate(err) {
			return nil, domain.ErrEmailTaken
		}
		return nil, err
	}
	res := &AuthResult{Home: "marketplace"}
	a := s.actorFromUser(&u, false)
	if len(in.GuestCart) > 0 {
		_, warn, err := s.MergeCart(ctx, a, in.GuestCart)
		if err == nil {
			res.CartWarnings = warn
		}
	}
	t, err := s.issueTokens(ctx, &u, false, ip, ua)
	if err != nil {
		return nil, err
	}
	uv := s.userView(&u)
	res.Tokens, res.User = t, &uv
	return res, nil
}

// Login is the single sign-in for every role (UI-01-02). The server decides where
// the user lands; admins must complete 2FA before receiving tokens.
func (s *Service) Login(ctx context.Context, in LoginInput, ip, ua string) (*AuthResult, error) {
	email := normEmail(in.Email)
	if email == "" || in.Password == "" {
		return nil, domain.Validation(map[string]string{"email": "required", "password": "required"})
	}
	u, err := s.r.UserByEmail(ctx, email)
	if err != nil {
		security.BurnPasswordCheck(in.Password)
		s.securityEvent(ctx, "", email, "login_failed", ip, "unknown email")
		return nil, domain.ErrBadCredentials
	}
	now := s.now()
	if u.Status == domain.UserDeleted {
		security.BurnPasswordCheck(in.Password)
		return nil, domain.ErrBadCredentials
	}
	if u.LockedUntil != nil && now.Before(*u.LockedUntil) {
		s.securityEvent(ctx, u.ID, email, "login_while_locked", ip, "")
		e := *domain.ErrAccountLocked
		e.Message = "Too many failed attempts. Try again after " + u.LockedUntil.Format(time.RFC3339)
		e.Fields = map[string]string{"lockedUntil": u.LockedUntil.Format(time.RFC3339)}
		return nil, &e
	}
	if !security.CheckPassword(u.PasswordHash, in.Password) {
		return nil, s.loginFailed(ctx, u, ip)
	}
	if u.Status == domain.UserBlocked {
		s.securityEvent(ctx, u.ID, email, "login_blocked_account", ip, "")
		return nil, domain.ErrAccountBlocked
	}
	_ = s.r.Users.Update(ctx, u.ID, bson.M{"$set": bson.M{"failedLogins": 0}, "$unset": bson.M{"lockedUntil": ""}})
	if u.IsAdmin() {
		return s.startAdminChallenge(ctx, u)
	}
	res := &AuthResult{Home: "marketplace"}
	if len(in.GuestCart) > 0 && u.HasRole(domain.RoleCustomer) {
		_, warn, err := s.MergeCart(ctx, s.actorFromUser(u, false), in.GuestCart)
		if err == nil {
			res.CartWarnings = warn
		}
	}
	t, err := s.issueTokens(ctx, u, false, ip, ua)
	if err != nil {
		return nil, err
	}
	s.securityEvent(ctx, u.ID, email, "login_success", ip, "")
	uv := s.userView(u)
	res.Tokens, res.User = t, &uv
	return res, nil
}

// loginFailed counts consecutive failures: admins 5 → 15 min lock (FR-1.8);
// customers/florists use the configurable (TBD-06) softer limit.
func (s *Service) loginFailed(ctx context.Context, u *domain.User, ip string) error {
	max, lock := s.Cfg.CustomerMaxFailedLogins, s.Cfg.CustomerLockout
	if u.IsAdmin() {
		max, lock = s.Cfg.AdminMaxFailedLogins, s.Cfg.AdminLockout
	}
	n := u.FailedLogins + 1
	set := bson.M{"failedLogins": n}
	if n >= max {
		until := s.now().Add(lock)
		set["lockedUntil"] = until
		set["failedLogins"] = 0
		s.securityEvent(ctx, u.ID, u.Email, "account_locked", ip, "")
		if u.IsAdmin() {
			s.notifyAdmins(ctx, domain.PermUsers, NSecurity, "Admin account locked", u.Email+" was locked after failed sign-in attempts", map[string]string{"userId": u.ID})
		}
		_ = s.r.Users.Update(ctx, u.ID, bson.M{"$set": set})
		e := *domain.ErrAccountLocked
		e.Fields = map[string]string{"lockedUntil": until.Format(time.RFC3339)}
		return &e
	}
	_ = s.r.Users.Update(ctx, u.ID, bson.M{"$set": set})
	s.securityEvent(ctx, u.ID, u.Email, "login_failed", ip, "")
	return domain.ErrBadCredentials
}

func (s *Service) startAdminChallenge(ctx context.Context, u *domain.User) (*AuthResult, error) {
	tok, _ := s.JWT.Issue(security.Claims{Sub: u.ID, Typ: "challenge", TV: u.TokenVersion}, 5*time.Minute)
	res := &AuthResult{TwoFactorRequired: true, ChallengeToken: tok, Home: "admin"}
	if !u.TOTPConfirmed {
		secret := security.NewTOTPSecret()
		if err := s.r.Users.Update(ctx, u.ID, bson.M{"$set": bson.M{"totpSecretEnc": s.Cipher.Encrypt(secret)}}); err != nil {
			return nil, err
		}
		res.TwoFactorSetup = &TwoFactorSetup{Secret: secret, OTPAuthURL: security.OTPAuthURL(s.Cfg.TwoFactorIssuer, u.Email, secret)}
	}
	return res, nil
}

// VerifyTwoFactor completes admin sign-in. Wrong codes count as failed attempts.
func (s *Service) VerifyTwoFactor(ctx context.Context, challenge, code, ip, ua string) (*AuthResult, error) {
	c, err := s.JWT.Parse(challenge)
	if err != nil || c.Typ != "challenge" {
		return nil, domain.ErrSessionExpired
	}
	u, err := s.r.Users.Get(ctx, c.Sub)
	if err != nil || !u.IsAdmin() || u.Status != domain.UserActive || u.TokenVersion != c.TV {
		return nil, domain.ErrSessionExpired
	}
	if u.LockedUntil != nil && s.now().Before(*u.LockedUntil) {
		return nil, domain.ErrAccountLocked
	}
	secret, err := s.Cipher.Decrypt(u.TOTPSecretEnc)
	if err != nil || !security.VerifyTOTP(secret, code, s.Now()) {
		s.securityEvent(ctx, u.ID, u.Email, "2fa_failed", ip, "")
		if err := s.loginFailed(ctx, u, ip); errors.Is(err, domain.ErrBadCredentials) {
			return nil, domain.ErrInvalid2FA
		} else {
			return nil, err
		}
	}
	_ = s.r.Users.Update(ctx, u.ID, bson.M{"$set": bson.M{"totpConfirmed": true, "failedLogins": 0}, "$unset": bson.M{"lockedUntil": ""}})
	u.TOTPConfirmed = true
	t, err := s.issueTokens(ctx, u, true, ip, ua)
	if err != nil {
		return nil, err
	}
	s.securityEvent(ctx, u.ID, u.Email, "admin_login_success", ip, "")
	uv := s.userView(u)
	uv.Permissions = s.permissionsOf(ctx, u)
	return &AuthResult{Tokens: t, User: &uv, Home: "admin"}, nil
}

func (s *Service) permissionsOf(ctx context.Context, u *domain.User) []string {
	if u.HasRole(domain.RoleSuperAdmin) {
		return append([]string{}, domain.AllPermissions...)
	}
	p, err := s.r.AdminPerms.FindOne(ctx, bson.M{"adminId": u.ID})
	if err != nil {
		return []string{}
	}
	return p.Permissions
}

func (s *Service) issueTokens(ctx context.Context, u *domain.User, mfa bool, ip, ua string) (*Tokens, error) {
	access, aexp := s.JWT.Issue(security.Claims{Sub: u.ID, Roles: u.Roles, TV: u.TokenVersion, MFA: mfa, Typ: "access"}, s.Cfg.AccessTokenTTL)
	refresh := security.RandomToken(32)
	rexp := s.now().Add(s.Cfg.RefreshTokenTTL)
	if mfa {
		rexp = s.now().Add(12 * time.Hour) // admin sessions are shorter
	}
	sess := domain.Session{ID: repository.NewID(), UserID: u.ID, TokenHash: security.HashToken(refresh), TokenVersion: u.TokenVersion,
		IP: ip, UserAgent: clean(ua, 200), ExpiresAt: rexp, CreatedAt: s.now()}
	if mfa {
		sess.UserAgent = "mfa|" + sess.UserAgent
	}
	if err := s.r.Sessions.Insert(ctx, &sess); err != nil {
		return nil, err
	}
	return &Tokens{AccessToken: access, AccessExpiresAt: aexp.UTC(), RefreshToken: refresh, RefreshExpiresAt: rexp}, nil
}

// Refresh rotates the refresh token. The new access token carries the user's current
// roles — so a customer who became a seller gets "florist" without signing in again.
func (s *Service) Refresh(ctx context.Context, refresh, ip, ua string) (*AuthResult, error) {
	sess, err := s.r.Sessions.FindOne(ctx, bson.M{"tokenHash": security.HashToken(refresh)})
	if err != nil || sess.RevokedAt != nil || s.now().After(sess.ExpiresAt) {
		return nil, domain.ErrSessionExpired
	}
	u, err := s.r.Users.Get(ctx, sess.UserID)
	if err != nil || u.Status != domain.UserActive || u.TokenVersion != sess.TokenVersion {
		return nil, domain.ErrSessionExpired
	}
	now := s.now()
	// single use: revoke the old token (guarded so a replay can't rotate twice)
	n, err := s.r.Sessions.UpdateWhere(ctx, bson.M{"_id": sess.ID, "revokedAt": nil}, bson.M{"$set": bson.M{"revokedAt": now}})
	if err != nil || n == 0 {
		return nil, domain.ErrSessionExpired
	}
	mfa := strings.HasPrefix(sess.UserAgent, "mfa|")
	t, err := s.issueTokens(ctx, u, mfa && u.IsAdmin(), ip, ua)
	if err != nil {
		return nil, err
	}
	uv := s.userView(u)
	if u.IsAdmin() {
		uv.Permissions = s.permissionsOf(ctx, u)
	}
	home := "marketplace"
	if u.IsAdmin() {
		home = "admin"
	}
	return &AuthResult{Tokens: t, User: &uv, Home: home}, nil
}

func (s *Service) Logout(ctx context.Context, refresh string) error {
	_, err := s.r.Sessions.UpdateWhere(ctx, bson.M{"tokenHash": security.HashToken(refresh)}, bson.M{"$set": bson.M{"revokedAt": s.now()}})
	return err
}

// revokeAll invalidates every session of a user (block, password reset, deletion — FR-1.10).
func (s *Service) revokeAll(ctx context.Context, userID string) error {
	if err := s.r.Users.Update(ctx, userID, bson.M{"$inc": bson.M{"tokenVersion": 1}}); err != nil {
		return err
	}
	_, err := s.r.Sessions.UpdateMany(ctx, bson.M{"userId": userID, "revokedAt": nil}, bson.M{"$set": bson.M{"revokedAt": s.now()}})
	return err
}

// ForgotPassword always succeeds (no account enumeration) and emails a single-use link (FR-1.9).
func (s *Service) ForgotPassword(ctx context.Context, email, ip string) error {
	u, err := s.r.UserByEmail(ctx, email)
	if err != nil || u.Status == domain.UserDeleted {
		return nil
	}
	token := security.RandomToken(32)
	pr := domain.PasswordReset{ID: repository.NewID(), UserID: u.ID, TokenHash: security.HashToken(token), ExpiresAt: s.now().Add(s.Cfg.PasswordResetTTL), CreatedAt: s.now()}
	if err := s.r.PasswordResets.Insert(ctx, &pr); err != nil {
		return err
	}
	base := s.Cfg.WebURL
	if u.IsAdmin() {
		base = s.Cfg.AdminWebURL
	}
	link := base + "/reset-password?token=" + token
	subject, body := "Reset your Florist password", "Open this link to set a new password. It works once and expires in "+s.Cfg.PasswordResetTTL.String()+":\n\n"+link
	if u.Preferences.Language == "ru" {
		subject, body = "Сброс пароля Florist", "Откройте ссылку, чтобы задать новый пароль. Она работает один раз и действует "+s.Cfg.PasswordResetTTL.String()+":\n\n"+link
	}
	s.securityEvent(ctx, u.ID, u.Email, "password_reset_requested", ip, "")
	return s.Mailer.Send(ctx, adapters.Email{To: u.Email, Subject: subject, Text: body})
}

func (s *Service) ResetPassword(ctx context.Context, token, newPassword, ip string) error {
	if !validPassword(newPassword) {
		return domain.Validation(map[string]string{"password": "weak_password"})
	}
	pr, err := s.r.PasswordResets.FindOne(ctx, bson.M{"tokenHash": security.HashToken(token)})
	if err != nil || pr.UsedAt != nil || s.now().After(pr.ExpiresAt) {
		return domain.ErrResetLinkInvalid
	}
	n, err := s.r.PasswordResets.UpdateWhere(ctx, bson.M{"_id": pr.ID, "usedAt": nil}, bson.M{"$set": bson.M{"usedAt": s.now()}})
	if err != nil || n == 0 {
		return domain.ErrResetLinkInvalid
	}
	hash, err := security.HashPassword(newPassword)
	if err != nil {
		return err
	}
	if err := s.r.Users.Update(ctx, pr.UserID, bson.M{"$set": bson.M{"passwordHash": hash, "failedLogins": 0, "updatedAt": s.now()}, "$unset": bson.M{"lockedUntil": ""}}); err != nil {
		return err
	}
	s.securityEvent(ctx, pr.UserID, "", "password_reset", ip, "")
	return s.revokeAll(ctx, pr.UserID)
}

// Authenticate turns an access token into an Actor, re-checking the user's current
// status, token version and roles in the database on every request.
func (s *Service) Authenticate(ctx context.Context, token, ip, ua string) (*Actor, error) {
	c, err := s.JWT.Parse(token)
	if err != nil {
		if errors.Is(err, security.ErrTokenExpired) {
			return nil, domain.ErrSessionExpired
		}
		return nil, domain.ErrUnauthorized
	}
	if c.Typ != "access" {
		return nil, domain.ErrUnauthorized
	}
	u, err := s.r.Users.Get(ctx, c.Sub)
	if err != nil {
		return nil, domain.ErrUnauthorized
	}
	if u.Status == domain.UserBlocked {
		return nil, domain.ErrAccountBlocked
	}
	if u.Status != domain.UserActive || u.TokenVersion != c.TV {
		return nil, domain.ErrSessionExpired
	}
	a := s.actorFromUser(u, c.MFA)
	a.IP, a.UA = ip, ua
	if u.IsAdmin() {
		if !c.MFA {
			return nil, domain.ErrUnauthorized
		}
		a.Perms = map[string]bool{}
		for _, p := range s.permissionsOf(ctx, u) {
			a.Perms[p] = true
		}
	}
	return a, nil
}

func (s *Service) actorFromUser(u *domain.User, mfa bool) *Actor {
	return &Actor{UserID: u.ID, Email: u.Email, Name: fullName(u), Roles: append([]string{}, u.Roles...), ShopID: u.ShopID, MFA: mfa}
}

// RegisterDevice stores a push token (FR-9.1).
func (s *Service) RegisterDevice(ctx context.Context, a *Actor, token, platform string) error {
	token = clean(token, 400)
	if token == "" {
		return domain.Validation(map[string]string{"token": "required"})
	}
	if platform != "ios" && platform != "android" && platform != "web" {
		platform = "android"
	}
	return s.r.DeviceTokens.Upsert(ctx, bson.M{"token": token}, bson.M{"$set": bson.M{"userId": a.UserID, "platform": platform, "updatedAt": s.now()}, "$setOnInsert": bson.M{"_id": repository.NewID()}})
}
