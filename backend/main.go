package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const (
	accessCookie  = "access_token"
	refreshCookie = "refresh_token"
	accessTTL     = 900
	refreshTTL    = 604800
	jwtIss        = "workorders"
	jwtAud        = "workorders-api"
)

type Config struct {
	Port          string
	MongoURI      string
	JWTSecret     string
	CookieSecret  string
	CORSOrigins   map[string]bool
	AppURL        string
	Prod          bool
	ResendKey     string
	ResendFrom    string
	AIEnabled     bool
	AIBaseURL     string
	AIAPIKey      string
	AIModel       string
	AITriageMode  string
	AIWorkHours   string
}

type App struct {
	cfg       Config
	client    *mongo.Client
	db        *mongo.Database
	startedAt time.Time
	rlMu      sync.Mutex
	rlBuckets map[string]*rlWindow
}

type rlWindow struct {
	count int
	reset time.Time
}

type Actor struct {
	ID   string
	OID  primitive.ObjectID
	Role string
	SID  string
}

type ctxKey int

const actorCtxKey ctxKey = 1

func loadConfig() Config {
	origins := map[string]bool{}
	for _, o := range strings.Split(envOr("CORS_ORIGIN", "http://localhost:5173"), ",") {
		if o = strings.TrimSpace(o); o != "" {
			origins[o] = true
		}
	}
	return Config{
		Port:         envOr("PORT", "4000"),
		MongoURI:     os.Getenv("MONGODB_URI"),
		JWTSecret:    os.Getenv("JWT_SECRET"),
		CookieSecret: os.Getenv("COOKIE_SECRET"),
		CORSOrigins:  origins,
		AppURL:       envOr("APP_URL", "http://localhost:5173"),
		Prod:         os.Getenv("NODE_ENV") == "production",
		ResendKey:    os.Getenv("RESEND_API_KEY"),
		ResendFrom:   os.Getenv("RESEND_FROM"),
		AIEnabled:    os.Getenv("AI_ENABLED") == "true",
		AIBaseURL:    strings.TrimRight(os.Getenv("AI_BASE_URL"), "/"),
		AIAPIKey:     os.Getenv("AI_API_KEY"),
		AIModel:      envOr("AI_MODEL", "gpt-4o-mini"),
		AITriageMode: envOr("AGENT_TRIAGE_MODE", "suggest"),
		AIWorkHours:  envOr("AGENT_WORKING_HOURS", "*"),
	}
}

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func dbNameFromURI(uri string) string {
	u, err := url.Parse(uri)
	if err == nil {
		if name := strings.TrimPrefix(u.Path, "/"); name != "" {
			return name
		}
	}
	return "workorders"
}

func main() {
	cfg := loadConfig()
	if cfg.MongoURI == "" || len(cfg.JWTSecret) < 32 || len(cfg.CookieSecret) < 32 {
		log.Fatal("MONGODB_URI, JWT_SECRET (>=32), and COOKIE_SECRET (>=32) are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(cfg.MongoURI).SetMaxPoolSize(64))
	if err != nil {
		log.Fatalf("mongo connect: %v", err)
	}
	if err := client.Ping(ctx, nil); err != nil {
		log.Fatalf("mongo ping: %v", err)
	}

	app := &App{
		cfg:       cfg,
		client:    client,
		db:        client.Database(dbNameFromURI(cfg.MongoURI)),
		startedAt: time.Now(),
		rlBuckets: map[string]*rlWindow{},
	}
	app.ensureIndexes(ctx)

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           app.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
	}

	go func() {
		log.Printf("workorders-api (Go) listening on :%s", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("listen: %v", err)
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	shutCtx, shutCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutCancel()
	_ = srv.Shutdown(shutCtx)
	_ = client.Disconnect(shutCtx)
}

func (a *App) ensureIndexes(ctx context.Context) {
	_, _ = a.db.Collection("users").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "email", Value: 1}},
		Options: options.Index().SetUnique(true),
	})
	_, _ = a.db.Collection("refreshsessions").Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tokenHash", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "expiresAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)},
	})
	_, _ = a.db.Collection("workorders").Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "owner", Value: 1}, {Key: "deletedAt", Value: 1}, {Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}},
		{Keys: bson.D{{Key: "deletedAt", Value: 1}, {Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}},
	})
}

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", a.handleHealth)
	mux.HandleFunc("GET /ready", a.handleReady)

	// Auth
	mux.HandleFunc("POST /api/v1/auth/register", a.rateLimit(10, 15*time.Minute, a.handleRegister))
	mux.HandleFunc("POST /api/v1/auth/login", a.rateLimit(20, 15*time.Minute, a.handleLogin))
	mux.HandleFunc("POST /api/v1/auth/logout", a.handleLogout)
	mux.HandleFunc("POST /api/v1/auth/logout-all", a.requireAuth(a.handleLogoutAll))
	mux.HandleFunc("POST /api/v1/auth/refresh", a.handleRefresh)
	mux.HandleFunc("POST /api/v1/auth/forgot-password", a.rateLimit(5, 15*time.Minute, a.handleForgotPassword))
	mux.HandleFunc("POST /api/v1/auth/reset-password", a.handleResetPassword)

	// Profile
	mux.HandleFunc("GET /api/v1/users/me", a.requireAuth(a.handleMe))
	mux.HandleFunc("PATCH /api/v1/users/me", a.requireAuth(a.handleUpdateProfile))
	mux.HandleFunc("POST /api/v1/users/me/password", a.requireAuth(a.handleChangePassword))

	// Work orders
	mux.HandleFunc("GET /api/v1/work-orders", a.requireAuth(a.handleListWorkOrders))
	mux.HandleFunc("POST /api/v1/work-orders", a.requireAuth(a.handleCreateWorkOrder))
	mux.HandleFunc("GET /api/v1/work-orders/{id}", a.requireAuth(a.handleGetWorkOrder))
	mux.HandleFunc("PATCH /api/v1/work-orders/{id}", a.requireAuth(a.handleUpdateWorkOrder))
	mux.HandleFunc("DELETE /api/v1/work-orders/{id}", a.requireAuth(a.handleDeleteWorkOrder))

	// Admin
	mux.HandleFunc("GET /api/v1/admin/work-orders", a.requireAuth(a.handleAdminListWorkOrders))
	mux.HandleFunc("GET /api/v1/admin/users", a.requireAdmin(a.handleAdminListUsers))
	mux.HandleFunc("PATCH /api/v1/admin/users/{id}/role", a.requireAdmin(a.handleAdminUpdateRole))
	mux.HandleFunc("PATCH /api/v1/admin/users/{id}/status", a.requireAdmin(a.handleAdminUpdateStatus))
	mux.HandleFunc("PATCH /api/v1/admin/users/{id}/ai", a.requireAdmin(a.handleAdminUpdateAI))
	mux.HandleFunc("GET /api/v1/admin/metrics", a.requireAdmin(a.handleAdminMetrics))

	// Agent admin & AI copilot
	mux.HandleFunc("GET /api/v1/admin/agents/triage", a.requireAdmin(a.handleAgentGetConfig))
	mux.HandleFunc("PATCH /api/v1/admin/agents/triage/config", a.requireAdmin(a.handleAgentUpdateConfig))
	mux.HandleFunc("POST /api/v1/admin/agents/triage/run", a.requireAdmin(a.handleAgentManualRun))
	mux.HandleFunc("POST /api/v1/admin/agents/disable", a.requireAdmin(a.handleAgentDisable))
	mux.HandleFunc("GET /api/v1/admin/agents/runs", a.requireAdmin(a.handleAgentListRuns))
	mux.HandleFunc("GET /api/v1/admin/agents/runs/{id}", a.requireAdmin(a.handleAgentRunDetail))
	mux.HandleFunc("GET /api/v1/ai/sessions", a.requireAuth(a.handleAIListSessions))
	mux.HandleFunc("POST /api/v1/ai/sessions", a.requireAuth(a.handleAICreateSession))
	mux.HandleFunc("POST /api/v1/ai/sessions/{id}/messages", a.requireAuth(a.handleAIMessages))
	mux.HandleFunc("POST /api/v1/ai/tool-calls/{id}/decide", a.requireAuth(a.handleAIDecide))

	return a.middleware(mux)
}

func (a *App) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		if origin := r.Header.Get("Origin"); origin != "" && a.cfg.CORSOrigins[origin] {
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Credentials", "true")
			h.Set("Vary", "Origin")
		}
		if r.Method == http.MethodOptions {
			h.Set("Access-Control-Allow-Methods", "GET,POST,PATCH,DELETE,OPTIONS")
			h.Set("Access-Control-Allow-Headers", "Content-Type,Authorization")
			h.Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

var healthOKBytes = []byte(`{"status":"ok"}`)
var readyDegradedBytes = []byte(`{"status":"degraded"}`)

func (a *App) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(healthOKBytes)
}

func (a *App) handleReady(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	w.Header().Set("Content-Type", "application/json")
	if err := a.client.Ping(ctx, nil); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write(readyDegradedBytes)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(healthOKBytes)
}

func (a *App) rateLimit(limit int, win time.Duration, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := clientIP(r) + "|" + r.URL.Path
		now := time.Now()
		a.rlMu.Lock()
		b := a.rlBuckets[key]
		if b == nil || now.After(b.reset) {
			b = &rlWindow{count: 0, reset: now.Add(win)}
			a.rlBuckets[key] = b
		}
		b.count++
		over := b.count > limit
		a.rlMu.Unlock()
		if over {
			writeErr(w, http.StatusTooManyRequests, "RATE_LIMITED", "Too many requests, try again later", nil)
			return
		}
		next(w, r)
	}
}

func clientIP(r *http.Request) string {
	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		return xri
	}
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		return strings.TrimSpace(strings.Split(xff, ",")[0])
	}
	return r.RemoteAddr
}

// ── Envelopes & JSON ────────────────────────────────────────────────────────

type fieldErr struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeOK(w http.ResponseWriter, status int, data any) {
	writeJSON(w, status, map[string]any{"success": true, "data": data})
}

func writeErr(w http.ResponseWriter, status int, code, msg string, details []fieldErr) {
	errObj := map[string]any{"code": code, "message": msg}
	if len(details) > 0 {
		errObj["details"] = details
	}
	writeJSON(w, status, map[string]any{"success": false, "error": errObj, "requestId": randHex(8)})
}

func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 32*1024))
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return nil
}

// ── Crypto: Signed Cookies, HS256 JWT, HMAC Cursors ─────────────────────────

func hmacB64RawStd(data, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(data))
	return base64.RawStdEncoding.EncodeToString(mac.Sum(nil))
}

func hmacB64RawURL(data, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(data))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func signCookieVal(val, secret string) string {
	return "s:" + val + "." + hmacB64RawStd(val, secret)
}

func unsignCookieVal(raw, secret string) (string, bool) {
	if dec, err := url.PathUnescape(raw); err == nil {
		raw = dec
	}
	if !strings.HasPrefix(raw, "s:") {
		return "", false
	}
	body := raw[2:]
	dot := strings.LastIndexByte(body, '.')
	if dot <= 0 {
		return "", false
	}
	val, sig := body[:dot], body[dot+1:]
	exp := hmacB64RawStd(val, secret)
	if subtle.ConstantTimeCompare([]byte(sig), []byte(exp)) != 1 {
		return "", false
	}
	return val, true
}

type jwtClaims struct {
	Sub  string `json:"sub"`
	Role string `json:"role"`
	SID  string `json:"sid"`
	Iss  string `json:"iss"`
	Aud  string `json:"aud"`
	Iat  int64  `json:"iat"`
	Exp  int64  `json:"exp"`
}

var jwtHeaderB64 = base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))

func signJWT(sub, role, sid, secret string, ttl int64) (string, error) {
	now := time.Now().Unix()
	payload, err := json.Marshal(jwtClaims{
		Sub: sub, Role: role, SID: sid, Iss: jwtIss, Aud: jwtAud, Iat: now, Exp: now + ttl,
	})
	if err != nil {
		return "", err
	}
	unsigned := jwtHeaderB64 + "." + base64.RawURLEncoding.EncodeToString(payload)
	return unsigned + "." + hmacB64RawURL(unsigned, secret), nil
}

func verifyJWT(tok, secret string) (jwtClaims, error) {
	var c jwtClaims
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return c, errors.New("malformed jwt")
	}
	expSig := hmacB64RawURL(parts[0]+"."+parts[1], secret)
	if subtle.ConstantTimeCompare([]byte(parts[2]), []byte(expSig)) != 1 {
		return c, errors.New("bad signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return c, err
	}
	if c.Iss != jwtIss || c.Aud != jwtAud || time.Now().Unix() >= c.Exp || c.Sub == "" {
		return c, errors.New("invalid claims")
	}
	return c, nil
}

type cursorPayload struct {
	CreatedAt string `json:"createdAt"`
	ID        string `json:"id"`
}

func signCursor(p cursorPayload, secret string) string {
	b, _ := json.Marshal(p)
	body := base64.RawURLEncoding.EncodeToString(b)
	return hmacB64RawURL(body, secret) + "." + body
}

func verifyCursor(raw, secret string) (*cursorPayload, bool) {
	dot := strings.IndexByte(raw, '.')
	if dot <= 0 {
		return nil, false
	}
	sig, body := raw[:dot], raw[dot+1:]
	if subtle.ConstantTimeCompare([]byte(sig), []byte(hmacB64RawURL(body, secret))) != 1 {
		return nil, false
	}
	dec, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return nil, false
	}
	var p cursorPayload
	if err := json.Unmarshal(dec, &p); err != nil || p.CreatedAt == "" || p.ID == "" {
		return nil, false
	}
	return &p, true
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func randToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (a *App) readSignedCookie(r *http.Request, name string) (string, bool) {
	c, err := r.Cookie(name)
	if err != nil || c.Value == "" {
		return "", false
	}
	return unsignCookieVal(c.Value, a.cfg.CookieSecret)
}

func (a *App) setAuthCookies(w http.ResponseWriter, accessTok, refreshTok string) {
	http.SetCookie(w, &http.Cookie{
		Name:     accessCookie,
		Value:    url.QueryEscape(signCookieVal(accessTok, a.cfg.CookieSecret)),
		Path:     "/",
		MaxAge:   accessTTL,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   a.cfg.Prod,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     refreshCookie,
		Value:    url.QueryEscape(signCookieVal(refreshTok, a.cfg.CookieSecret)),
		Path:     "/api/v1/auth",
		MaxAge:   refreshTTL,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   a.cfg.Prod,
	})
}

func (a *App) clearAuthCookies(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: accessCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: a.cfg.Prod})
	http.SetCookie(w, &http.Cookie{Name: refreshCookie, Value: "", Path: "/api/v1/auth", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: a.cfg.Prod})
}

func (a *App) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok, ok := a.readSignedCookie(r, accessCookie)
		if !ok {
			writeErr(w, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required", nil)
			return
		}
		claims, err := verifyJWT(tok, a.cfg.JWTSecret)
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "UNAUTHORIZED", "Invalid or expired token", nil)
			return
		}
		oid, err := primitive.ObjectIDFromHex(claims.Sub)
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "UNAUTHORIZED", "Invalid token subject", nil)
			return
		}
		ctx := context.WithValue(r.Context(), actorCtxKey, Actor{ID: claims.Sub, OID: oid, Role: claims.Role, SID: claims.SID})
		next(w, r.WithContext(ctx))
	}
}

func (a *App) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return a.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if actorOf(r).Role != "admin" {
			writeErr(w, http.StatusForbidden, "FORBIDDEN", "Admin access required", nil)
			return
		}
		next(w, r)
	})
}

func actorOf(r *http.Request) Actor {
	return r.Context().Value(actorCtxKey).(Actor)
}

func fmtTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func validPassword(p string) bool {
	if len(p) < 8 || len(p) > 72 {
		return false
	}
	var hasLetter, hasDigit bool
	for _, ch := range p {
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') {
			hasLetter = true
		} else if ch >= '0' && ch <= '9' {
			hasDigit = true
		}
	}
	return hasLetter && hasDigit
}

func validEmail(e string) bool {
	return len(e) >= 3 && len(e) <= 255 && strings.Count(e, "@") == 1 && strings.Contains(strings.Split(e, "@")[1], ".")
}

func parseOID(w http.ResponseWriter, raw string) (primitive.ObjectID, bool) {
	oid, err := primitive.ObjectIDFromHex(raw)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", fmt.Sprintf("Invalid id: %s", raw), []fieldErr{{Field: "id", Message: "Invalid ObjectId"}})
		return primitive.NilObjectID, false
	}
	return oid, true
}
