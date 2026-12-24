// Package httpapi is the API/edge layer (SAD §3.1): routing, DTO decoding, authentication,
// authorization gates, rate limiting and request tracing. Business decisions are made in
// package service; handlers only translate HTTP to service calls.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/Abdu1az1z01/flower_market_backend/internal/adapters"
	"github.com/Abdu1az1z01/flower_market_backend/internal/config"
	"github.com/Abdu1az1z01/flower_market_backend/internal/domain"
	"github.com/Abdu1az1z01/flower_market_backend/internal/security"
	"github.com/Abdu1az1z01/flower_market_backend/internal/service"
)

const apiPrefix = "/api/v1"

// Access levels for routes.
const (
	Public   = ""        // anyone (a valid token still identifies the viewer)
	User     = "user"    // any signed-in account
	Shopper  = "shopper" // customer role (florists keep it)
	Florist  = "florist" // customer with an active seller role
	AdminAny = "admin"   // admin or super admin after 2FA; module permission checked in service
	Super    = "super"   // super admin only
)

// Route is one endpoint; the same table drives the router and the OpenAPI document.
type Route struct {
	Method  string
	Path    string // relative to /api/v1, Go 1.22 pattern syntax
	Tag     string
	Summary string
	Access  string
	Req     any     // request body type (nil = none)
	Res     any     // response type
	Query   []Param // documented query parameters
	Status  int     // success status (default 200)
	Limit   string  // rate limit bucket: "auth" for sign-in style endpoints
	Raw     bool    // multipart / raw body
	H       func(w http.ResponseWriter, r *http.Request, a *service.Actor) error
}

type Param struct {
	Name, Type, Desc string
}

// Server wires everything together.
type Server struct {
	cfg    config.Config
	svc    *service.Service
	log    *slog.Logger
	outbox *adapters.Outbox
	routes []Route
	authRL *security.RateLimiter
	apiRL  *security.RateLimiter
	mux    *http.ServeMux
}

func New(cfg config.Config, svc *service.Service, log *slog.Logger, outbox *adapters.Outbox) *Server {
	s := &Server{cfg: cfg, svc: svc, log: log, outbox: outbox,
		authRL: security.NewRateLimiter(20, 10), apiRL: security.NewRateLimiter(600, 120), mux: http.NewServeMux()}
	s.routes = s.allRoutes()
	for _, f := range extraRoutes {
		s.routes = append(s.routes, f(s)...)
	}
	for _, rt := range s.routes {
		s.mount(rt)
	}
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) })
	s.mux.HandleFunc("GET /readyz", s.ready)
	s.mux.HandleFunc("GET /files/public/{key...}", s.publicFile)
	s.mux.HandleFunc("GET /files/private/{key...}", s.privateFile)
	s.mux.HandleFunc("GET "+apiPrefix+"/openapi.json", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, s.OpenAPI()) })
	s.mux.HandleFunc("GET /docs", s.swaggerUI)
	if cfg.EnableDevRoutes {
		s.devRoutes()
	}
	return s
}

// Routes exposes the route table (tests, OpenAPI export).
func (s *Server) Routes() []Route { return s.routes }

func (s *Server) Handler() http.Handler {
	return s.withRequestID(s.withLogging(s.withRecover(s.withSecurityHeaders(s.withCORS(s.mux)))))
}

// ---------- context ----------

type ctxKey int

const (
	keyRequestID ctxKey = iota
)

func requestID(ctx context.Context) string {
	v, _ := ctx.Value(keyRequestID).(string)
	return v
}

func clientIP(r *http.Request) string {
	if xf := r.Header.Get("X-Forwarded-For"); xf != "" {
		return strings.TrimSpace(strings.Split(xf, ",")[0])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// ---------- mounting a route ----------

func (s *Server) mount(rt Route) {
	pattern := rt.Method + " " + apiPrefix + rt.Path
	s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r)
		rl := s.apiRL
		if rt.Limit == "auth" {
			rl = s.authRL
		}
		if !rl.Allow(rt.Limit + "|" + ip) {
			writeErr(w, r, s.log, domain.ErrRateLimited)
			return
		}
		limit := int64(1 << 20)
		if rt.Raw {
			limit = 12 << 20
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		a, err := s.authenticate(r, rt.Access)
		if err != nil {
			writeErr(w, r, s.log, err)
			return
		}
		if err := rt.H(w, r, a); err != nil {
			writeErr(w, r, s.log, err)
		}
	})
}

// authenticate resolves the caller and applies the coarse access gate; fine-grained
// ownership and permission checks happen in the service layer.
func (s *Server) authenticate(r *http.Request, access string) (*service.Actor, error) {
	tok := ""
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		tok = strings.TrimSpace(h[7:])
	}
	var a *service.Actor
	if tok != "" {
		var err error
		a, err = s.svc.Authenticate(r.Context(), tok, clientIP(r), r.UserAgent())
		if err != nil {
			if access == Public {
				a = nil // an expired token on a public page just means "guest"
			} else {
				return nil, err
			}
		}
	}
	switch access {
	case Public:
		return a, nil
	case User:
		if a == nil {
			return nil, domain.ErrUnauthorized
		}
	case Shopper:
		if a == nil {
			return nil, domain.ErrUnauthorized
		}
		if !a.CanShop() {
			return nil, domain.ErrForbidden
		}
	case Florist:
		if a == nil {
			return nil, domain.ErrUnauthorized
		}
		// "switching the UI mode" can't grant this: the role comes from the database
		if !a.Has(domain.RoleFlorist) || a.ShopID == "" {
			return nil, domain.ErrForbidden
		}
	case AdminAny:
		if a == nil {
			return nil, domain.ErrUnauthorized
		}
		if !a.IsAdmin() || !a.MFA {
			return nil, domain.ErrForbidden
		}
	case Super:
		if a == nil {
			return nil, domain.ErrUnauthorized
		}
		if !a.IsSuperAdmin() || !a.MFA {
			return nil, domain.ErrForbidden
		}
	}
	return a, nil
}

// ---------- JSON helpers ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(v)
}

type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code      string            `json:"code"`
	Message   string            `json:"message"`
	Fields    map[string]string `json:"fields,omitempty"`
	RequestID string            `json:"requestId,omitempty"`
}

func writeErr(w http.ResponseWriter, r *http.Request, log *slog.Logger, err error) {
	if e, ok := domain.AsError(err); ok {
		writeJSON(w, e.Status, errorBody{errorDetail{Code: e.Code, Message: e.Message, Fields: e.Fields, RequestID: requestID(r.Context())}})
		return
	}
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		writeJSON(w, http.StatusRequestEntityTooLarge, errorBody{errorDetail{Code: "body_too_large", Message: "Request body is too large", RequestID: requestID(r.Context())}})
		return
	}
	var bad badRequest
	if errors.As(err, &bad) {
		writeJSON(w, http.StatusBadRequest, errorBody{errorDetail{Code: "bad_request", Message: bad.msg, RequestID: requestID(r.Context())}})
		return
	}
	log.Error("internal error", "err", err, "path", r.URL.Path, "request_id", requestID(r.Context()))
	writeJSON(w, http.StatusInternalServerError, errorBody{errorDetail{Code: "internal_error", Message: "Something went wrong", RequestID: requestID(r.Context())}})
}

type badRequest struct{ msg string }

func (b badRequest) Error() string { return b.msg }

// decode reads a JSON body strictly (unknown fields rejected) — input validation at the edge.
func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if errors.Is(err, io.EOF) {
			return badRequest{"request body is required"}
		}
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return err
		}
		return badRequest{"invalid JSON: " + err.Error()}
	}
	if dec.More() {
		return badRequest{"unexpected data after JSON body"}
	}
	return nil
}

func qInt(r *http.Request, k string, def int) int {
	if v, err := strconv.Atoi(r.URL.Query().Get(k)); err == nil {
		return v
	}
	return def
}

func qFloat(r *http.Request, k string) *float64 {
	if v, err := strconv.ParseFloat(r.URL.Query().Get(k), 64); err == nil {
		return &v
	}
	return nil
}

func qInt64(r *http.Request, k string) int64 {
	v, _ := strconv.ParseInt(r.URL.Query().Get(k), 10, 64)
	return v
}

func qTime(r *http.Request, k string) time.Time {
	v := r.URL.Query().Get(k)
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t.UTC()
	}
	if t, err := time.Parse("2006-01-02", v); err == nil {
		return t.UTC()
	}
	return time.Time{}
}

func qList(r *http.Request, k string) []string {
	var out []string
	for _, v := range r.URL.Query()[k] {
		for _, p := range strings.Split(v, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

// ---------- middleware ----------

func (s *Server) withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if id == "" || len(id) > 64 {
			id = security.RandomToken(9)
		}
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), keyRequestID, id)))
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *statusWriter) WriteHeader(c int) { w.status = c; w.ResponseWriter.WriteHeader(c) }
func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += n
	return n, err
}

func (s *Server) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		lvl := slog.LevelInfo
		if sw.status >= 500 {
			lvl = slog.LevelError
		} else if r.URL.Path == "/healthz" {
			lvl = slog.LevelDebug
		}
		s.log.Log(r.Context(), lvl, "http", "method", r.Method, "path", r.URL.Path, "status", sw.status, "bytes", sw.bytes,
			"duration_ms", time.Since(start).Milliseconds(), "ip", clientIP(r), "request_id", requestID(r.Context()))
	})
}

func (s *Server) withRecover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				s.log.Error("panic", "value", fmt.Sprint(v), "stack", string(debug.Stack()), "request_id", requestID(r.Context()))
				writeJSON(w, 500, errorBody{errorDetail{Code: "internal_error", Message: "Something went wrong", RequestID: requestID(r.Context())}})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		if s.cfg.IsProduction() {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		if r.URL.Path != "/docs" {
			h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; frame-ancestors 'none'")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withCORS(next http.Handler) http.Handler {
	allowed := map[string]bool{}
	for _, o := range s.cfg.CORSOrigins {
		allowed[strings.TrimSpace(o)] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && (allowed[origin] || allowed["*"]) {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Vary", "Origin")
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Idempotency-Key, X-Request-ID, Accept-Language")
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			h.Set("Access-Control-Expose-Headers", "X-Request-ID")
			h.Set("Access-Control-Max-Age", "600")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.svc.Repos.Store.Ping(ctx); err != nil {
		writeJSON(w, 503, map[string]string{"status": "unavailable"})
		return
	}
	writeJSON(w, 200, map[string]string{"status": "ready"})
}

// ---------- files ----------

func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, key string, private bool) {
	rc, mime, err := s.svc.OpenFile(r.Context(), key, private)
	if err != nil {
		writeErr(w, r, s.log, err)
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	if private {
		w.Header().Set("Cache-Control", "private, max-age=300")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=86400")
	}
	_, _ = io.Copy(w, rc)
}

func (s *Server) publicFile(w http.ResponseWriter, r *http.Request) {
	s.serveFile(w, r, r.PathValue("key"), false)
}

func (s *Server) privateFile(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	if !s.svc.Signer.Verify("/files/private/"+key, r.URL.Query().Get("exp"), r.URL.Query().Get("sig")) {
		writeErr(w, r, s.log, domain.ErrForbidden)
		return
	}
	s.serveFile(w, r, key, true)
}

func (s *Server) swaggerUI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, `<!doctype html><html><head><meta charset="utf-8"><title>Florist API</title>
<link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/swagger-ui-dist@5/swagger-ui.css"></head>
<body><div id="ui"></div><script src="https://cdn.jsdelivr.net/npm/swagger-ui-dist@5/swagger-ui-bundle.js"></script>
<script>SwaggerUIBundle({url:"`+apiPrefix+`/openapi.json",dom_id:"#ui",persistAuthorization:true})</script></body></html>`)
}
