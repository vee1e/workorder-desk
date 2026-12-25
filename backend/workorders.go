package main

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type WorkOrderDoc struct {
	ID          primitive.ObjectID `bson:"_id,omitempty"`
	Title       string             `bson:"title"`
	Description *string            `bson:"description"`
	Priority    string             `bson:"priority"`
	Status      string             `bson:"status"`
	Owner       primitive.ObjectID `bson:"owner"`
	Version     int                `bson:"version"`
	DeletedAt   *time.Time         `bson:"deletedAt"`
	CreatedAt   time.Time          `bson:"createdAt"`
	UpdatedAt   time.Time          `bson:"updatedAt"`
}

type OwnerInfo struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

func validStatus(s string) bool   { return s == "pending" || s == "in_progress" || s == "done" }
func validPriority(s string) bool { return s == "low" || s == "medium" || s == "high" }
func validRole(s string) bool     { return s == "admin" || s == "user" || s == "viewer" }

func (a *App) fetchOwners(ctx context.Context, ids []primitive.ObjectID) map[primitive.ObjectID]OwnerInfo {
	out := map[primitive.ObjectID]OwnerInfo{}
	if len(ids) == 0 {
		return out
	}
	cur, err := a.db.Collection("users").Find(ctx, bson.M{"_id": bson.M{"$in": ids}},
		options.Find().SetProjection(bson.M{"name": 1, "email": 1}))
	if err != nil {
		return out
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		var u struct {
			ID    primitive.ObjectID `bson:"_id"`
			Name  string             `bson:"name"`
			Email string             `bson:"email"`
		}
		if cur.Decode(&u) == nil {
			out[u.ID] = OwnerInfo{ID: u.ID.Hex(), Name: u.Name, Email: u.Email}
		}
	}
	return out
}

func toWorkOrderPublic(w WorkOrderDoc, owners map[primitive.ObjectID]OwnerInfo) map[string]any {
	ow, ok := owners[w.Owner]
	if !ok {
		ow = OwnerInfo{ID: w.Owner.Hex()}
	}
	return map[string]any{
		"id":          w.ID.Hex(),
		"title":       w.Title,
		"description": w.Description,
		"priority":    w.Priority,
		"status":      w.Status,
		"owner":       ow,
		"version":     w.Version,
		"createdAt":   fmtTime(w.CreatedAt),
		"updatedAt":   fmtTime(w.UpdatedAt),
	}
}

func (a *App) listWorkOrdersPage(w http.ResponseWriter, r *http.Request, ownerFilter *primitive.ObjectID) {
	q := r.URL.Query()
	limit := 20
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 {
			writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "limit must be 1..100", nil)
			return
		}
		limit = n
	}
	filter := bson.M{"deletedAt": nil}
	if ownerFilter != nil {
		filter["owner"] = *ownerFilter
	}
	if st := q.Get("status"); st != "" {
		if !validStatus(st) {
			writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid status", nil)
			return
		}
		filter["status"] = st
	}
	if pr := q.Get("priority"); pr != "" {
		if !validPriority(pr) {
			writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid priority", nil)
			return
		}
		filter["priority"] = pr
	}
	if s := strings.TrimSpace(q.Get("search")); s != "" {
		if len(s) > 64 {
			s = s[:64]
		}
		filter["title"] = primitive.Regex{Pattern: regexp.QuoteMeta(s), Options: "i"}
	}
	if curRaw := q.Get("cursor"); curRaw != "" {
		cp, ok := verifyCursor(curRaw, a.cfg.CookieSecret)
		if !ok {
			writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid cursor", []fieldErr{{Field: "cursor", Message: "Invalid cursor"}})
			return
		}
		ts, err1 := time.Parse(time.RFC3339Nano, cp.CreatedAt)
		oid, err2 := primitive.ObjectIDFromHex(cp.ID)
		if err1 != nil || err2 != nil {
			writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid cursor", nil)
			return
		}
		filter["$or"] = bson.A{
			bson.M{"createdAt": bson.M{"$lt": ts}},
			bson.M{"createdAt": ts, "_id": bson.M{"$lt": oid}},
		}
	}

	cur, err := a.db.Collection("workorders").Find(r.Context(), filter,
		options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}).SetLimit(int64(limit+1)))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "INTERNAL", "Database error", nil)
		return
	}
	defer cur.Close(r.Context())
	var docs []WorkOrderDoc
	if err := cur.All(r.Context(), &docs); err != nil {
		writeErr(w, http.StatusInternalServerError, "INTERNAL", "Database error", nil)
		return
	}
	hasMore := len(docs) > limit
	if hasMore {
		docs = docs[:limit]
	}
	ownerSet := map[primitive.ObjectID]bool{}
	var ownerIDs []primitive.ObjectID
	for _, d := range docs {
		if !ownerSet[d.Owner] {
			ownerSet[d.Owner] = true
			ownerIDs = append(ownerIDs, d.Owner)
		}
	}
	owners := a.fetchOwners(r.Context(), ownerIDs)
	items := make([]map[string]any, 0, len(docs))
	for _, d := range docs {
		items = append(items, toWorkOrderPublic(d, owners))
	}
	var nextCursor any = nil
	if hasMore && len(docs) > 0 {
		last := docs[len(docs)-1]
		nextCursor = signCursor(cursorPayload{CreatedAt: fmtTime(last.CreatedAt), ID: last.ID.Hex()}, a.cfg.CookieSecret)
	}
	writeOK(w, http.StatusOK, map[string]any{"items": items, "nextCursor": nextCursor})
}

func (a *App) handleListWorkOrders(w http.ResponseWriter, r *http.Request) {
	oid := actorOf(r).OID
	a.listWorkOrdersPage(w, r, &oid)
}

func (a *App) handleAdminListWorkOrders(w http.ResponseWriter, r *http.Request) {
	role := actorOf(r).Role
	if role != "admin" && role != "viewer" {
		writeErr(w, http.StatusForbidden, "FORBIDDEN", "Admin or viewer access required", nil)
		return
	}
	a.listWorkOrdersPage(w, r, nil)
}

func (a *App) handleCreateWorkOrder(w http.ResponseWriter, r *http.Request) {
	actor := actorOf(r)
	if actor.Role == "viewer" {
		writeErr(w, http.StatusForbidden, "FORBIDDEN", "Viewer accounts are read-only", nil)
		return
	}
	var in struct {
		Title       string  `json:"title"`
		Description *string `json:"description"`
		Priority    string  `json:"priority"`
		Status      string  `json:"status"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid JSON", nil)
		return
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Priority == "" {
		in.Priority = "medium"
	}
	if in.Status == "" {
		in.Status = "pending"
	}
	if len(in.Title) < 3 || len(in.Title) > 100 || !validPriority(in.Priority) || !validStatus(in.Status) {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid title, priority, or status", nil)
		return
	}
	if in.Description != nil {
		d := strings.TrimSpace(*in.Description)
		if len(d) > 2000 {
			writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Description too long", nil)
			return
		}
		in.Description = &d
	}
	now := time.Now().UTC()
	doc := WorkOrderDoc{
		ID:          primitive.NewObjectID(),
		Title:       in.Title,
		Description: in.Description,
		Priority:    in.Priority,
		Status:      in.Status,
		Owner:       actor.OID,
		Version:     1,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if _, err := a.db.Collection("workorders").InsertOne(r.Context(), doc); err != nil {
		writeErr(w, http.StatusInternalServerError, "INTERNAL", "Failed to create work order", nil)
		return
	}
	owners := a.fetchOwners(r.Context(), []primitive.ObjectID{actor.OID})
	writeOK(w, http.StatusCreated, toWorkOrderPublic(doc, owners))
}

func (a *App) handleGetWorkOrder(w http.ResponseWriter, r *http.Request) {
	oid, ok := parseOID(w, r.PathValue("id"))
	if !ok {
		return
	}
	var doc WorkOrderDoc
	if err := a.db.Collection("workorders").FindOne(r.Context(), bson.M{"_id": oid, "deletedAt": nil}).Decode(&doc); err != nil {
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "Work order not found", nil)
		return
	}
	actor := actorOf(r)
	if actor.Role != "admin" && actor.Role != "viewer" && doc.Owner != actor.OID {
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "Work order not found", nil)
		return
	}
	owners := a.fetchOwners(r.Context(), []primitive.ObjectID{doc.Owner})
	writeOK(w, http.StatusOK, toWorkOrderPublic(doc, owners))
}

func (a *App) handleUpdateWorkOrder(w http.ResponseWriter, r *http.Request) {
	actor := actorOf(r)
	if actor.Role == "viewer" {
		writeErr(w, http.StatusForbidden, "FORBIDDEN", "Viewer accounts are read-only", nil)
		return
	}
	oid, ok := parseOID(w, r.PathValue("id"))
	if !ok {
		return
	}
	var raw map[string]any
	if err := decodeJSON(r, &raw); err != nil {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid JSON", nil)
		return
	}
	vf, ok := raw["version"].(float64)
	if !ok || vf < 1 || vf != float64(int(vf)) {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "version is required", nil)
		return
	}
	version := int(vf)
	patch := bson.M{"updatedAt": time.Now().UTC()}
	changed := 0
	if v, exists := raw["title"]; exists {
		s, ok := v.(string)
		s = strings.TrimSpace(s)
		if !ok || len(s) < 3 || len(s) > 100 {
			writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid title", nil)
			return
		}
		patch["title"] = s
		changed++
	}
	if v, exists := raw["description"]; exists {
		if v == nil {
			patch["description"] = nil
		} else if s, ok := v.(string); ok && len(strings.TrimSpace(s)) <= 2000 {
			patch["description"] = strings.TrimSpace(s)
		} else {
			writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid description", nil)
			return
		}
		changed++
	}
	if v, exists := raw["priority"]; exists {
		s, ok := v.(string)
		if !ok || !validPriority(s) {
			writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid priority", nil)
			return
		}
		patch["priority"] = s
		changed++
	}
	if v, exists := raw["status"]; exists {
		s, ok := v.(string)
		if !ok || !validStatus(s) {
			writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid status", nil)
			return
		}
		patch["status"] = s
		changed++
	}
	if changed == 0 {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "At least one field besides version is required", nil)
		return
	}

	pred := bson.M{"_id": oid, "version": version, "deletedAt": nil}
	if actor.Role != "admin" {
		pred["owner"] = actor.OID
	}
	var updated WorkOrderDoc
	err := a.db.Collection("workorders").FindOneAndUpdate(r.Context(), pred,
		bson.M{"$set": patch, "$inc": bson.M{"version": 1}},
		options.FindOneAndUpdate().SetReturnDocument(options.After),
	).Decode(&updated)
	if err != nil {
		var cur WorkOrderDoc
		if a.db.Collection("workorders").FindOne(r.Context(), bson.M{"_id": oid, "deletedAt": nil}).Decode(&cur) == nil &&
			(actor.Role == "admin" || cur.Owner == actor.OID) {
			writeErr(w, http.StatusConflict, "CONFLICT_VERSION", "Work order was modified by another request", nil)
			return
		}
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "Work order not found", nil)
		return
	}
	owners := a.fetchOwners(r.Context(), []primitive.ObjectID{updated.Owner})
	writeOK(w, http.StatusOK, toWorkOrderPublic(updated, owners))
}

func (a *App) handleDeleteWorkOrder(w http.ResponseWriter, r *http.Request) {
	actor := actorOf(r)
	if actor.Role == "viewer" {
		writeErr(w, http.StatusForbidden, "FORBIDDEN", "Viewer accounts are read-only", nil)
		return
	}
	oid, ok := parseOID(w, r.PathValue("id"))
	if !ok {
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if err := decodeJSON(r, &in); err != nil || in.Version < 1 {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "version is required", nil)
		return
	}
	var existing WorkOrderDoc
	if err := a.db.Collection("workorders").FindOne(r.Context(), bson.M{"_id": oid}).Decode(&existing); err != nil {
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "Work order not found", nil)
		return
	}
	if existing.DeletedAt != nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if actor.Role != "admin" && existing.Owner != actor.OID {
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "Work order not found", nil)
		return
	}
	res, err := a.db.Collection("workorders").UpdateOne(r.Context(),
		bson.M{"_id": oid, "version": in.Version, "deletedAt": nil},
		bson.M{"$set": bson.M{"deletedAt": time.Now().UTC()}})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "INTERNAL", "Database error", nil)
		return
	}
	if res.MatchedCount == 0 {
		writeErr(w, http.StatusConflict, "CONFLICT_VERSION", "Work order version mismatch", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ── Admin Users & Metrics ───────────────────────────────────────────────────

func (a *App) handleAdminListUsers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	if page < 1 {
		page = 1
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit < 1 || limit > 100 {
		limit = 20
	}
	filter := bson.M{}
	if role := q.Get("role"); role != "" && validRole(role) {
		filter["role"] = role
	}
	if s := strings.TrimSpace(q.Get("search")); s != "" {
		rx := primitive.Regex{Pattern: regexp.QuoteMeta(s), Options: "i"}
		filter["$or"] = bson.A{bson.M{"name": rx}, bson.M{"email": rx}}
	}
	total, _ := a.db.Collection("users").CountDocuments(r.Context(), filter)
	cur, err := a.db.Collection("users").Find(r.Context(), filter,
		options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetSkip(int64((page-1)*limit)).SetLimit(int64(limit)))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "INTERNAL", "Database error", nil)
		return
	}
	defer cur.Close(r.Context())
	var docs []UserDoc
	_ = cur.All(r.Context(), &docs)
	items := make([]map[string]any, 0, len(docs))
	for _, u := range docs {
		items = append(items, u.toAdmin())
	}
	writeOK(w, http.StatusOK, map[string]any{"items": items, "page": page, "limit": limit, "total": total})
}

func (a *App) handleAdminUpdateRole(w http.ResponseWriter, r *http.Request) {
	oid, ok := parseOID(w, r.PathValue("id"))
	if !ok {
		return
	}
	if oid == actorOf(r).OID {
		writeErr(w, http.StatusForbidden, "FORBIDDEN", "Cannot change your own role", nil)
		return
	}
	var in struct {
		Role string `json:"role"`
	}
	if err := decodeJSON(r, &in); err != nil || !validRole(in.Role) {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid role", nil)
		return
	}
	var target UserDoc
	if err := a.db.Collection("users").FindOne(r.Context(), bson.M{"_id": oid}).Decode(&target); err != nil {
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "User not found", nil)
		return
	}
	if target.Role == "admin" && in.Role != "admin" {
		if n, _ := a.db.Collection("users").CountDocuments(r.Context(), bson.M{"role": "admin"}); n <= 1 {
			writeErr(w, http.StatusForbidden, "FORBIDDEN", "Cannot demote the last admin", nil)
			return
		}
		_, _ = a.db.Collection("refreshsessions").UpdateMany(r.Context(), bson.M{"userId": oid, "revokedAt": nil}, bson.M{"$set": bson.M{"revokedAt": time.Now().UTC()}})
	}
	var updated UserDoc
	_ = a.db.Collection("users").FindOneAndUpdate(r.Context(), bson.M{"_id": oid},
		bson.M{"$set": bson.M{"role": in.Role, "updatedAt": time.Now().UTC()}},
		options.FindOneAndUpdate().SetReturnDocument(options.After),
	).Decode(&updated)
	writeOK(w, http.StatusOK, updated.toAdmin())
}

func (a *App) handleAdminUpdateStatus(w http.ResponseWriter, r *http.Request) {
	oid, ok := parseOID(w, r.PathValue("id"))
	if !ok {
		return
	}
	if oid == actorOf(r).OID {
		writeErr(w, http.StatusForbidden, "FORBIDDEN", "Cannot change your own status", nil)
		return
	}
	var in struct {
		IsActive *bool `json:"isActive"`
	}
	if err := decodeJSON(r, &in); err != nil || in.IsActive == nil {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "isActive is required", nil)
		return
	}
	var updated UserDoc
	err := a.db.Collection("users").FindOneAndUpdate(r.Context(), bson.M{"_id": oid},
		bson.M{"$set": bson.M{"isActive": *in.IsActive, "updatedAt": time.Now().UTC()}},
		options.FindOneAndUpdate().SetReturnDocument(options.After),
	).Decode(&updated)
	if err != nil {
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "User not found", nil)
		return
	}
	if !*in.IsActive {
		_, _ = a.db.Collection("refreshsessions").UpdateMany(r.Context(), bson.M{"userId": oid, "revokedAt": nil}, bson.M{"$set": bson.M{"revokedAt": time.Now().UTC()}})
	}
	writeOK(w, http.StatusOK, updated.toAdmin())
}

func (a *App) handleAdminUpdateAI(w http.ResponseWriter, r *http.Request) {
	oid, ok := parseOID(w, r.PathValue("id"))
	if !ok {
		return
	}
	if oid == actorOf(r).OID {
		writeErr(w, http.StatusForbidden, "FORBIDDEN", "Cannot change your own AI access", nil)
		return
	}
	var in struct {
		AIEnabled *bool `json:"aiEnabled"`
	}
	if err := decodeJSON(r, &in); err != nil || in.AIEnabled == nil {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "aiEnabled is required", nil)
		return
	}
	var updated UserDoc
	err := a.db.Collection("users").FindOneAndUpdate(r.Context(), bson.M{"_id": oid},
		bson.M{"$set": bson.M{"aiEnabled": *in.AIEnabled, "updatedAt": time.Now().UTC()}},
		options.FindOneAndUpdate().SetReturnDocument(options.After),
	).Decode(&updated)
	if err != nil {
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "User not found", nil)
		return
	}
	writeOK(w, http.StatusOK, updated.toAdmin())
}

func (a *App) handleAdminMetrics(w http.ResponseWriter, r *http.Request) {
	users, _ := a.db.Collection("users").CountDocuments(r.Context(), bson.M{})
	wos, _ := a.db.Collection("workorders").CountDocuments(r.Context(), bson.M{"deletedAt": nil})
	writeOK(w, http.StatusOK, map[string]any{
		"users":         users,
		"workOrders":    wos,
		"uptimeSeconds": int64(time.Since(a.startedAt).Seconds()),
	})
}
