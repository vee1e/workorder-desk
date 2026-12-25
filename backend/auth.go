package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"golang.org/x/crypto/bcrypt"
)

type UserDoc struct {
	ID                       primitive.ObjectID `bson:"_id,omitempty"`
	Email                    string             `bson:"email"`
	PasswordHash             string             `bson:"passwordHash"`
	Name                     string             `bson:"name"`
	Role                     string             `bson:"role"`
	IsActive                 bool               `bson:"isActive"`
	AIEnabled                *bool              `bson:"aiEnabled,omitempty"`
	LastLoginAt              *time.Time         `bson:"lastLoginAt"`
	FailedLoginCount         int                `bson:"failedLoginCount"`
	FailedLoginWindowStartAt *time.Time         `bson:"failedLoginWindowStartAt"`
	LockedUntil              *time.Time         `bson:"lockedUntil"`
	PasswordReset            *struct {
		TokenHash string    `bson:"tokenHash"`
		ExpiresAt time.Time `bson:"expiresAt"`
	} `bson:"passwordReset,omitempty"`
	CreatedAt time.Time `bson:"createdAt"`
	UpdatedAt time.Time `bson:"updatedAt"`
}

type RefreshSessionDoc struct {
	ID        primitive.ObjectID `bson:"_id,omitempty"`
	UserID    primitive.ObjectID `bson:"userId"`
	FamilyID  string             `bson:"familyId"`
	TokenHash string             `bson:"tokenHash"`
	UsedAt    *time.Time         `bson:"usedAt"`
	RevokedAt *time.Time         `bson:"revokedAt"`
	ExpiresAt time.Time          `bson:"expiresAt"`
	CreatedAt time.Time          `bson:"createdAt"`
	UserAgent string             `bson:"userAgent,omitempty"`
	IP        string             `bson:"ip,omitempty"`
}

func (u UserDoc) toPublic() map[string]any {
	return map[string]any{
		"id":        u.ID.Hex(),
		"email":     u.Email,
		"name":      u.Name,
		"role":      u.Role,
		"createdAt": fmtTime(u.CreatedAt),
		"updatedAt": fmtTime(u.UpdatedAt),
	}
}

func (u UserDoc) toAdmin() map[string]any {
	m := u.toPublic()
	m["isActive"] = u.IsActive
	if u.LastLoginAt != nil {
		m["lastLoginAt"] = fmtTime(*u.LastLoginAt)
	} else {
		m["lastLoginAt"] = nil
	}
	ai := true
	if u.AIEnabled != nil {
		ai = *u.AIEnabled
	}
	m["aiEnabled"] = ai
	return m
}

var dummyBcryptHash, _ = bcrypt.GenerateFromPassword([]byte("dummy-timing-guard-123"), bcrypt.DefaultCost)

func (a *App) issueSession(ctx context.Context, w http.ResponseWriter, u UserDoc, r *http.Request) error {
	rawRefresh := randToken()
	now := time.Now().UTC()
	sess := RefreshSessionDoc{
		ID:        primitive.NewObjectID(),
		UserID:    u.ID,
		FamilyID:  randHex(16),
		TokenHash: sha256Hex(rawRefresh),
		ExpiresAt: now.Add(refreshTTL * time.Second),
		CreatedAt: now,
		UserAgent: r.UserAgent(),
		IP:        clientIP(r),
	}
	if _, err := a.db.Collection("refreshsessions").InsertOne(ctx, sess); err != nil {
		return err
	}
	accessTok, err := signJWT(u.ID.Hex(), u.Role, sess.ID.Hex(), a.cfg.JWTSecret, accessTTL)
	if err != nil {
		return err
	}
	a.setAuthCookies(w, accessTok, rawRefresh)
	return nil
}

func (a *App) handleRegister(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		Name     string `json:"name"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid JSON body", nil)
		return
	}
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	in.Name = strings.TrimSpace(in.Name)
	if !validEmail(in.Email) || !validPassword(in.Password) || in.Name == "" || len(in.Name) > 80 {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid email, name, or password (8-72 chars with letter & digit)", nil)
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), 10)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "INTERNAL", "Failed to hash password", nil)
		return
	}
	now := time.Now().UTC()
	ai := true
	u := UserDoc{
		ID:           primitive.NewObjectID(),
		Email:        in.Email,
		PasswordHash: string(hash),
		Name:         in.Name,
		Role:         "user",
		IsActive:     true,
		AIEnabled:    &ai,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if _, err := a.db.Collection("users").InsertOne(r.Context(), u); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			writeErr(w, http.StatusConflict, "EMAIL_TAKEN", "Email is already registered", nil)
			return
		}
		writeErr(w, http.StatusInternalServerError, "INTERNAL", "Failed to create user", nil)
		return
	}
	if err := a.issueSession(r.Context(), w, u, r); err != nil {
		writeErr(w, http.StatusInternalServerError, "INTERNAL", "Failed to issue session", nil)
		return
	}
	writeOK(w, http.StatusCreated, u.toPublic())
}

func (a *App) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &in); err != nil || strings.TrimSpace(in.Email) == "" || in.Password == "" {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Email and password are required", nil)
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	var u UserDoc
	err := a.db.Collection("users").FindOne(r.Context(), bson.M{"email": email}).Decode(&u)
	if err != nil {
		_ = bcrypt.CompareHashAndPassword(dummyBcryptHash, []byte(in.Password))
		writeErr(w, http.StatusUnauthorized, "AUTH_GENERIC", "Invalid email or password", nil)
		return
	}
	now := time.Now().UTC()
	if u.LockedUntil != nil && u.LockedUntil.After(now) {
		_ = bcrypt.CompareHashAndPassword(dummyBcryptHash, []byte(in.Password))
		writeErr(w, http.StatusUnauthorized, "AUTH_GENERIC", "Invalid email or password", nil)
		return
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(in.Password)); err != nil {
		count := 1
		winStart := now
		if u.FailedLoginWindowStartAt != nil && now.Sub(*u.FailedLoginWindowStartAt) < 15*time.Minute {
			count = u.FailedLoginCount + 1
			winStart = *u.FailedLoginWindowStartAt
		}
		upd := bson.M{"failedLoginCount": count, "failedLoginWindowStartAt": winStart}
		if count >= 5 {
			lock := now.Add(15 * time.Minute)
			upd["lockedUntil"] = lock
		}
		_, _ = a.db.Collection("users").UpdateByID(r.Context(), u.ID, bson.M{"$set": upd})
		writeErr(w, http.StatusUnauthorized, "AUTH_GENERIC", "Invalid email or password", nil)
		return
	}
	if !u.IsActive {
		writeErr(w, http.StatusUnauthorized, "AUTH_GENERIC", "Invalid email or password", nil)
		return
	}
	_, _ = a.db.Collection("users").UpdateByID(r.Context(), u.ID, bson.M{"$set": bson.M{
		"failedLoginCount": 0, "failedLoginWindowStartAt": nil, "lockedUntil": nil, "lastLoginAt": now,
	}})
	if err := a.issueSession(r.Context(), w, u, r); err != nil {
		writeErr(w, http.StatusInternalServerError, "INTERNAL", "Failed to issue session", nil)
		return
	}
	writeOK(w, http.StatusOK, u.toPublic())
}

func (a *App) handleLogout(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	if rt, ok := a.readSignedCookie(r, refreshCookie); ok {
		var sess RefreshSessionDoc
		if err := a.db.Collection("refreshsessions").FindOne(r.Context(), bson.M{"tokenHash": sha256Hex(rt)}).Decode(&sess); err == nil {
			_, _ = a.db.Collection("refreshsessions").UpdateMany(r.Context(), bson.M{"familyId": sess.FamilyID}, bson.M{"$set": bson.M{"revokedAt": now}})
		}
	} else if at, ok := a.readSignedCookie(r, accessCookie); ok {
		if claims, err := verifyJWT(at, a.cfg.JWTSecret); err == nil {
			if sid, err := primitive.ObjectIDFromHex(claims.SID); err == nil {
				_, _ = a.db.Collection("refreshsessions").UpdateByID(r.Context(), sid, bson.M{"$set": bson.M{"revokedAt": now}})
			}
		}
	}
	a.clearAuthCookies(w)
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) handleLogoutAll(w http.ResponseWriter, r *http.Request) {
	_, _ = a.db.Collection("refreshsessions").UpdateMany(r.Context(), bson.M{"userId": actorOf(r).OID, "revokedAt": nil}, bson.M{"$set": bson.M{"revokedAt": time.Now().UTC()}})
	a.clearAuthCookies(w)
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) handleRefresh(w http.ResponseWriter, r *http.Request) {
	rt, ok := a.readSignedCookie(r, refreshCookie)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "UNAUTHORIZED", "Missing refresh token", nil)
		return
	}
	var sess RefreshSessionDoc
	if err := a.db.Collection("refreshsessions").FindOne(r.Context(), bson.M{"tokenHash": sha256Hex(rt)}).Decode(&sess); err != nil {
		writeErr(w, http.StatusUnauthorized, "UNAUTHORIZED", "Invalid refresh token", nil)
		return
	}
	now := time.Now().UTC()
	if sess.RevokedAt != nil || sess.ExpiresAt.Before(now) {
		writeErr(w, http.StatusUnauthorized, "UNAUTHORIZED", "Refresh session expired", nil)
		return
	}
	if sess.UsedAt != nil {
		_, _ = a.db.Collection("refreshsessions").UpdateMany(r.Context(), bson.M{"familyId": sess.FamilyID}, bson.M{"$set": bson.M{"revokedAt": now}})
		writeErr(w, http.StatusUnauthorized, "REFRESH_REUSE", "Refresh token reuse detected", nil)
		return
	}
	var u UserDoc
	if err := a.db.Collection("users").FindOne(r.Context(), bson.M{"_id": sess.UserID}).Decode(&u); err != nil || !u.IsActive {
		writeErr(w, http.StatusUnauthorized, "UNAUTHORIZED", "User unavailable", nil)
		return
	}
	_, _ = a.db.Collection("refreshsessions").UpdateByID(r.Context(), sess.ID, bson.M{"$set": bson.M{"usedAt": now}})
	rawNext := randToken()
	nextSess := RefreshSessionDoc{
		ID:        primitive.NewObjectID(),
		UserID:    u.ID,
		FamilyID:  sess.FamilyID,
		TokenHash: sha256Hex(rawNext),
		ExpiresAt: now.Add(refreshTTL * time.Second),
		CreatedAt: now,
		UserAgent: r.UserAgent(),
		IP:        clientIP(r),
	}
	if _, err := a.db.Collection("refreshsessions").InsertOne(r.Context(), nextSess); err != nil {
		writeErr(w, http.StatusInternalServerError, "INTERNAL", "Failed to rotate session", nil)
		return
	}
	accessTok, _ := signJWT(u.ID.Hex(), u.Role, nextSess.ID.Hex(), a.cfg.JWTSecret, accessTTL)
	a.setAuthCookies(w, accessTok, rawNext)
	writeOK(w, http.StatusOK, u.toPublic())
}

func (a *App) handleForgotPassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email string `json:"email"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid JSON", nil)
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	var u UserDoc
	if err := a.db.Collection("users").FindOne(r.Context(), bson.M{"email": email}).Decode(&u); err == nil {
		tok := randToken()
		_, _ = a.db.Collection("users").UpdateByID(r.Context(), u.ID, bson.M{"$set": bson.M{
			"passwordReset": bson.M{"tokenHash": sha256Hex(tok), "expiresAt": time.Now().UTC().Add(time.Hour)},
		}})
		if a.cfg.ResendKey != "" && a.cfg.ResendFrom != "" {
			go a.sendResetEmail(email, tok)
		}
	}
	writeOK(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) sendResetEmail(to, tok string) {
	link := strings.TrimRight(a.cfg.AppURL, "/") + "/reset-password?token=" + tok
	body, _ := json.Marshal(map[string]any{
		"from":    a.cfg.ResendFrom,
		"to":      []string{to},
		"subject": "Reset your Work Order Desk password",
		"html":    `<p>Reset your password: <a href="` + link + `">` + link + `</a></p>`,
	})
	req, _ := http.NewRequest(http.MethodPost, "https://api.resend.com/emails", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+a.cfg.ResendKey)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err == nil {
		_ = resp.Body.Close()
	}
}

func (a *App) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &in); err != nil || in.Token == "" || !validPassword(in.Password) {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid token or password", nil)
		return
	}
	var u UserDoc
	err := a.db.Collection("users").FindOne(r.Context(), bson.M{
		"passwordReset.tokenHash": sha256Hex(in.Token),
		"passwordReset.expiresAt": bson.M{"$gt": time.Now().UTC()},
	}).Decode(&u)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid or expired token", []fieldErr{{Field: "token", Message: "Invalid or expired token"}})
		return
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte(in.Password), 10)
	now := time.Now().UTC()
	_, _ = a.db.Collection("users").UpdateByID(r.Context(), u.ID, bson.M{
		"$set":   bson.M{"passwordHash": string(hash), "updatedAt": now},
		"$unset": bson.M{"passwordReset": ""},
	})
	_, _ = a.db.Collection("refreshsessions").UpdateMany(r.Context(), bson.M{"userId": u.ID, "revokedAt": nil}, bson.M{"$set": bson.M{"revokedAt": now}})
	u.UpdatedAt = now
	_ = a.issueSession(r.Context(), w, u, r)
	writeOK(w, http.StatusOK, u.toPublic())
}

// ── Profile ─────────────────────────────────────────────────────────────────

func (a *App) handleMe(w http.ResponseWriter, r *http.Request) {
	var u UserDoc
	if err := a.db.Collection("users").FindOne(r.Context(), bson.M{"_id": actorOf(r).OID}).Decode(&u); err != nil {
		writeErr(w, http.StatusUnauthorized, "UNAUTHORIZED", "User not found", nil)
		return
	}
	writeOK(w, http.StatusOK, u.toPublic())
}

func (a *App) handleUpdateProfile(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid JSON", nil)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Name must be 1-80 chars", nil)
		return
	}
	var u UserDoc
	now := time.Now().UTC()
	err := a.db.Collection("users").FindOneAndUpdate(r.Context(),
		bson.M{"_id": actorOf(r).OID},
		bson.M{"$set": bson.M{"name": in.Name, "updatedAt": now}},
	).Decode(&u)
	if err != nil {
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "User not found", nil)
		return
	}
	u.Name = in.Name
	u.UpdatedAt = now
	writeOK(w, http.StatusOK, u.toPublic())
}

func (a *App) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if err := decodeJSON(r, &in); err != nil || in.CurrentPassword == "" || !validPassword(in.NewPassword) {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid password input", nil)
		return
	}
	var u UserDoc
	if err := a.db.Collection("users").FindOne(r.Context(), bson.M{"_id": actorOf(r).OID}).Decode(&u); err != nil {
		writeErr(w, http.StatusUnauthorized, "UNAUTHORIZED", "User not found", nil)
		return
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(in.CurrentPassword)); err != nil {
		writeErr(w, http.StatusUnauthorized, "AUTH_GENERIC", "Current password is incorrect", nil)
		return
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte(in.NewPassword), 10)
	now := time.Now().UTC()
	_, _ = a.db.Collection("users").UpdateByID(r.Context(), u.ID, bson.M{"$set": bson.M{"passwordHash": string(hash), "updatedAt": now}})
	_, _ = a.db.Collection("refreshsessions").UpdateMany(r.Context(), bson.M{"userId": u.ID, "revokedAt": nil}, bson.M{"$set": bson.M{"revokedAt": now}})
	u.UpdatedAt = now
	_ = a.issueSession(r.Context(), w, u, r)
	writeOK(w, http.StatusOK, u.toPublic())
}
