package domain

import (
	"errors"
	"fmt"
	"net/http"
)

// Error is a business error with a stable machine code that clients translate (EN/RU).
type Error struct {
	Code    string            // e.g. "own_shop_purchase"
	Status  int               // HTTP status
	Message string            // English fallback text
	Fields  map[string]string // field → code, for validation errors
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func newErr(status int, code, msg string) *Error {
	return &Error{Code: code, Status: status, Message: msg}
}

// Errf builds an error with a custom message.
func Errf(status int, code, format string, a ...any) *Error {
	return newErr(status, code, fmt.Sprintf(format, a...))
}

// Validation returns a 422 with per-field codes.
func Validation(fields map[string]string) *Error {
	return &Error{Code: "validation_failed", Status: http.StatusUnprocessableEntity, Message: "Some fields are invalid", Fields: fields}
}

var (
	ErrUnauthorized     = newErr(http.StatusUnauthorized, "unauthorized", "Sign in first")
	ErrSessionExpired   = newErr(http.StatusUnauthorized, "session_expired", "Session expired, sign in again")
	ErrForbidden        = newErr(http.StatusForbidden, "forbidden", "You don't have permission for this")
	ErrNotFound         = newErr(http.StatusNotFound, "not_found", "Not found")
	ErrBadCredentials   = newErr(http.StatusUnauthorized, "invalid_credentials", "Email or password is incorrect")
	ErrAccountBlocked   = newErr(http.StatusForbidden, "account_blocked", "This account is blocked. You can submit an appeal.")
	ErrAccountLocked    = newErr(http.StatusTooManyRequests, "account_locked", "Too many failed attempts. Try again later.")
	ErrInvalid2FA       = newErr(http.StatusUnauthorized, "invalid_2fa_code", "That code is incorrect")
	ErrEmailTaken       = newErr(http.StatusConflict, "email_taken", "An account with this email already exists")
	ErrPhoneTaken       = newErr(http.StatusConflict, "phone_taken", "An account with this phone already exists")
	ErrResetLinkInvalid = newErr(http.StatusBadRequest, "reset_link_invalid", "This link is invalid or has expired")
	ErrOwnShop          = newErr(http.StatusForbidden, "own_shop_purchase", "You can't buy from or request a bouquet at your own shop")
	ErrNotBuyable       = newErr(http.StatusConflict, "product_unavailable", "This product isn't available")
	ErrOutOfStock       = newErr(http.StatusConflict, "out_of_stock", "This option is out of stock")
	ErrCartEmpty        = newErr(http.StatusConflict, "cart_empty", "Your cart is empty")
	ErrCartInvalid      = newErr(http.StatusConflict, "cart_has_invalid_items", "Remove unavailable items from your cart first")
	ErrNoDeliveryZone   = newErr(http.StatusConflict, "delivery_unavailable", "Delivery isn't available at this address")
	ErrPickupSlot       = newErr(http.StatusUnprocessableEntity, "pickup_slot_invalid", "Choose a pickup time within the shop's opening hours")
	ErrBadTransition    = newErr(http.StatusConflict, "invalid_status_transition", "This status change isn't allowed now")
	ErrCannotCancel     = newErr(http.StatusConflict, "cannot_cancel", "This order can't be cancelled any more")
	ErrShopExists       = newErr(http.StatusConflict, "shop_exists", "This account already has a shop")
	ErrShopNotActive    = newErr(http.StatusForbidden, "shop_not_active", "Your shop is not active")
	ErrNotPurchased     = newErr(http.StatusForbidden, "review_not_allowed", "Only customers who bought this product can review it")
	ErrAlreadyReviewed  = newErr(http.StatusConflict, "already_reviewed", "You already reviewed this purchase")
	ErrChatForbidden    = newErr(http.StatusForbidden, "chat_forbidden", "This conversation is private")
	ErrFileType         = newErr(http.StatusUnsupportedMediaType, "file_type_not_allowed", "This file type isn't allowed")
	ErrFileTooLarge     = newErr(http.StatusRequestEntityTooLarge, "file_too_large", "The file is too large")
	ErrConflict         = newErr(http.StatusConflict, "conflict", "The request conflicts with the current state")
	ErrRateLimited      = newErr(http.StatusTooManyRequests, "rate_limited", "Too many requests, slow down")
	ErrTBD              = newErr(http.StatusNotImplemented, "not_decided", "This rule is still TBD in the requirements")
)

// AsError extracts a *Error.
func AsError(err error) (*Error, bool) {
	var e *Error
	if errors.As(err, &e) {
		return e, true
	}
	return nil, false
}
