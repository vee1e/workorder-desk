package main

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type AgentConfigDoc struct {
	ID             primitive.ObjectID  `bson:"_id,omitempty"`
	Name           string              `bson:"name"`
	Enabled        bool                `bson:"enabled"`
	Mode           string              `bson:"mode"`
	AllowedFields  []string            `bson:"allowedFields"`
	DailyActionCap int                 `bson:"dailyActionCap"`
	FlagThreshold  string              `bson:"flagThreshold"`
	WorkingHours   string              `bson:"workingHours"`
	UpdatedBy      *primitive.ObjectID `bson:"updatedBy"`
	UpdatedAt      time.Time           `bson:"updatedAt"`
}

func (c AgentConfigDoc) toPublic() map[string]any {
	var updBy any
	if c.UpdatedBy != nil {
		updBy = c.UpdatedBy.Hex()
	}
	fields := c.AllowedFields
	if fields == nil {
		fields = []string{"priority"}
	}
	return map[string]any{
		"name": c.Name, "enabled": c.Enabled, "mode": c.Mode, "allowedFields": fields,
		"dailyActionCap": c.DailyActionCap, "flagThreshold": c.FlagThreshold,
		"workingHours": c.WorkingHours, "updatedBy": updBy, "updatedAt": fmtTime(c.UpdatedAt),
	}
}

func (a *App) ensureTriageConfig(ctx context.Context) AgentConfigDoc {
	var c AgentConfigDoc
	if a.db.Collection("agentconfigs").FindOne(ctx, bson.M{"name": "triage"}).Decode(&c) == nil {
		return c
	}
	c = AgentConfigDoc{
		ID: primitive.NewObjectID(), Name: "triage", Enabled: a.cfg.AIEnabled, Mode: a.cfg.AITriageMode,
		AllowedFields: []string{"priority"}, DailyActionCap: 50, FlagThreshold: "high",
		WorkingHours: a.cfg.AIWorkHours, UpdatedAt: time.Now().UTC(),
	}
	_, _ = a.db.Collection("agentconfigs").InsertOne(ctx, c)
	return c
}

func (a *App) handleAgentGetConfig(w http.ResponseWriter, r *http.Request) {
	writeOK(w, http.StatusOK, a.ensureTriageConfig(r.Context()).toPublic())
}

func (a *App) handleAgentUpdateConfig(w http.ResponseWriter, r *http.Request) {
	before := a.ensureTriageConfig(r.Context())
	var in struct {
		Mode           *string `json:"mode"`
		DailyActionCap *int    `json:"dailyActionCap"`
		FlagThreshold  *string `json:"flagThreshold"`
		WorkingHours   *string `json:"workingHours"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid JSON", nil)
		return
	}
	now, actor := time.Now().UTC(), actorOf(r)
	patch := bson.M{"updatedBy": actor.OID, "updatedAt": now}
	if in.Mode != nil && (*in.Mode == "suggest" || *in.Mode == "auto-apply") {
		patch["mode"] = *in.Mode
	}
	if in.DailyActionCap != nil && *in.DailyActionCap > 0 {
		patch["dailyActionCap"] = *in.DailyActionCap
	}
	if in.FlagThreshold != nil && validPriority(*in.FlagThreshold) {
		patch["flagThreshold"] = *in.FlagThreshold
	}
	if in.WorkingHours != nil {
		patch["workingHours"] = *in.WorkingHours
	}
	var after AgentConfigDoc
	_ = a.db.Collection("agentconfigs").FindOneAndUpdate(r.Context(), bson.M{"name": "triage"},
		bson.M{"$set": patch}, options.FindOneAndUpdate().SetReturnDocument(options.After),
	).Decode(&after)
	_, _ = a.db.Collection("agentconfigaudits").InsertOne(r.Context(), bson.M{
		"agentName": "triage", "actorId": actor.OID, "action": "config.update",
		"before": before, "after": after, "createdAt": now, "updatedAt": now,
	})
	writeOK(w, http.StatusOK, after.toPublic())
}

func (a *App) handleAgentDisable(w http.ResponseWriter, r *http.Request) {
	before := a.ensureTriageConfig(r.Context())
	now, actor := time.Now().UTC(), actorOf(r)
	_, _ = a.db.Collection("agentconfigs").UpdateOne(r.Context(), bson.M{"name": "triage"},
		bson.M{"$set": bson.M{"enabled": false, "updatedBy": actor.OID, "updatedAt": now}})
	_, _ = a.db.Collection("agentconfigaudits").InsertOne(r.Context(), bson.M{
		"agentName": "triage", "actorId": actor.OID, "action": "config.disable",
		"before": before, "after": bson.M{"enabled": false}, "createdAt": now, "updatedAt": now,
	})
	writeOK(w, http.StatusOK, map[string]bool{"enabled": false})
}

func (a *App) handleAgentListRuns(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit < 1 || limit > 100 {
		limit = 20
	}
	total, _ := a.db.Collection("agentruns").CountDocuments(r.Context(), bson.M{})
	cur, err := a.db.Collection("agentruns").Find(r.Context(), bson.M{},
		options.Find().SetSort(bson.D{{Key: "startedAt", Value: -1}}).SetSkip(int64((page-1)*limit)).SetLimit(int64(limit)))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "INTERNAL", "Database error", nil)
		return
	}
	defer cur.Close(r.Context())
	var raw []bson.M
	_ = cur.All(r.Context(), &raw)
	items := make([]map[string]any, 0, len(raw))
	for _, doc := range raw {
		items = append(items, mapRunDoc(doc))
	}
	writeOK(w, http.StatusOK, map[string]any{"items": items, "page": page, "limit": limit, "total": total})
}

func (a *App) handleAgentRunDetail(w http.ResponseWriter, r *http.Request) {
	oid, ok := parseOID(w, r.PathValue("id"))
	if !ok {
		return
	}
	var run bson.M
	if err := a.db.Collection("agentruns").FindOne(r.Context(), bson.M{"_id": oid}).Decode(&run); err != nil {
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "Run not found", nil)
		return
	}
	writeOK(w, http.StatusOK, map[string]any{"run": mapRunDoc(run), "messages": []any{}, "toolCalls": []any{}})
}

func mapRunDoc(doc bson.M) map[string]any {
	out := map[string]any{
		"mode": doc["mode"], "status": doc["status"], "model": doc["model"],
		"inputTokens": doc["inputTokens"], "outputTokens": doc["outputTokens"], "actorId": nil, "finishedAt": nil,
	}
	if id, ok := doc["_id"].(primitive.ObjectID); ok {
		out["id"] = id.Hex()
	}
	if aid, ok := doc["actorId"].(primitive.ObjectID); ok {
		out["actorId"] = aid.Hex()
	}
	if s, ok := doc["agentName"].(string); ok {
		out["agentName"] = s
	}
	if t, ok := doc["startedAt"].(primitive.DateTime); ok {
		out["startedAt"] = fmtTime(t.Time())
	}
	if t, ok := doc["finishedAt"].(primitive.DateTime); ok {
		out["finishedAt"] = fmtTime(t.Time())
	}
	return out
}

func (a *App) handleAIUnavailable(w http.ResponseWriter, _ *http.Request) {
	writeErr(w, http.StatusServiceUnavailable, "AI_UNAVAILABLE", "AI provider is not configured", nil)
}

func (a *App) handleAgentManualRun(w http.ResponseWriter, r *http.Request)  { a.handleAIUnavailable(w, r) }
func (a *App) handleAIListSessions(w http.ResponseWriter, r *http.Request)  { a.handleAIUnavailable(w, r) }
func (a *App) handleAICreateSession(w http.ResponseWriter, r *http.Request) { a.handleAIUnavailable(w, r) }
func (a *App) handleAIMessages(w http.ResponseWriter, r *http.Request)      { a.handleAIUnavailable(w, r) }
func (a *App) handleAIDecide(w http.ResponseWriter, r *http.Request)        { a.handleAIUnavailable(w, r) }
