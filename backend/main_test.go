package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCryptoAndValidation(t *testing.T) {
	secret := "0123456789abcdef0123456789abcdef"

	// Signed cookie roundtrip + tamper rejection
	signed := signCookieVal("hello-world", secret)
	if got, ok := unsignCookieVal(signed, secret); !ok || got != "hello-world" {
		t.Fatalf("cookie roundtrip failed: got=%q ok=%v", got, ok)
	}
	if _, ok := unsignCookieVal(signed+"x", secret); ok {
		t.Fatal("tampered cookie should fail")
	}

	// HS256 JWT sign & verify
	tok, err := signJWT("507f1f77bcf86cd799439011", "admin", "sess1", secret, 900)
	if err != nil {
		t.Fatalf("signJWT: %v", err)
	}
	claims, err := verifyJWT(tok, secret)
	if err != nil || claims.Role != "admin" || claims.SID != "sess1" {
		t.Fatalf("verifyJWT failed: %+v err=%v", claims, err)
	}
	if _, err := verifyJWT(tok, "wrong-secret-0123456789abcdef0123"); err == nil {
		t.Fatal("wrong secret should fail")
	}

	// Cursor HMAC roundtrip
	cur := signCursor(cursorPayload{CreatedAt: "2026-01-01T00:00:00Z", ID: "abc"}, secret)
	if p, ok := verifyCursor(cur, secret); !ok || p.ID != "abc" {
		t.Fatalf("cursor roundtrip failed: %+v ok=%v", p, ok)
	}
	if _, ok := verifyCursor(cur+"bad", secret); ok {
		t.Fatal("tampered cursor should fail")
	}

	// Validators
	if !validPassword("Admin1234") || validPassword("short1") || validPassword("onlyletters") {
		t.Fatal("validPassword failed")
	}
	if !validEmail("a@b.com") || validEmail("nope") {
		t.Fatal("validEmail failed")
	}
}

func TestHealthAndCORS(t *testing.T) {
	app := &App{
		cfg: Config{
			CORSOrigins:  map[string]bool{"https://workorder.lverma.com": true},
			CookieSecret: "0123456789abcdef0123456789abcdef",
			JWTSecret:    "0123456789abcdef0123456789abcdef",
		},
		rlBuckets: map[string]*rlWindow{},
	}
	h := app.routes()

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	req.Header.Set("Origin", "https://workorder.lverma.com")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 200 || rr.Body.String() != `{"status":"ok"}` {
		t.Fatalf("health unexpected: %d %s", rr.Code, rr.Body.String())
	}
	if rr.Header().Get("Access-Control-Allow-Origin") != "https://workorder.lverma.com" {
		t.Fatalf("missing CORS header: %v", rr.Header())
	}

	// Unauthenticated work-orders returns 401
	rr2 := httptest.NewRecorder()
	h.ServeHTTP(rr2, httptest.NewRequest(http.MethodGet, "/api/v1/work-orders", nil))
	if rr2.Code != 401 {
		t.Fatalf("expected 401, got %d", rr2.Code)
	}
}
