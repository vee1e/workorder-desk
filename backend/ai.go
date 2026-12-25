package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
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

var (
	approvalMu   sync.Mutex
	approvalChs  = map[string]chan bool{}
	approvalOwn  = map[string]string{}
	llmHTTP      = &http.Client{Timeout: 60 * time.Second}
)

type llmMsg struct {
	Role       string        `json:"role"`
	Content    any           `json:"content"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
	Name       string        `json:"name,omitempty"`
	ToolCalls  []llmToolCall `json:"tool_calls,omitempty"`
}

type llmToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

var copilotTools = []map[string]any{
	{"type": "function", "function": map[string]any{
		"name": "list_work_orders", "description": "List the current user's work orders, optionally filtered by status, priority, or title search.",
		"parameters": map[string]any{"type": "object", "properties": map[string]any{
			"status":   map[string]any{"type": "string", "enum": []string{"pending", "in_progress", "done"}},
			"priority": map[string]any{"type": "string", "enum": []string{"low", "medium", "high"}},
			"search":   map[string]any{"type": "string"},
		}},
	}},
	{"type": "function", "function": map[string]any{
		"name": "create_work_order", "description": "Create a new work order (requires user approval).",
		"parameters": map[string]any{"type": "object", "required": []string{"title"}, "properties": map[string]any{
			"title":       map[string]any{"type": "string"},
			"description": map[string]any{"type": "string"},
			"priority":    map[string]any{"type": "string", "enum": []string{"low", "medium", "high"}},
			"status":      map[string]any{"type": "string", "enum": []string{"pending", "in_progress", "done"}},
		}},
	}},
	{"type": "function", "function": map[string]any{
		"name": "update_work_order", "description": "Update an existing work order by id (requires user approval).",
		"parameters": map[string]any{"type": "object", "required": []string{"id"}, "properties": map[string]any{
			"id":          map[string]any{"type": "string"},
			"title":       map[string]any{"type": "string"},
			"description": map[string]any{"type": "string"},
			"priority":    map[string]any{"type": "string", "enum": []string{"low", "medium", "high"}},
			"status":      map[string]any{"type": "string", "enum": []string{"pending", "in_progress", "done"}},
		}},
	}},
	{"type": "function", "function": map[string]any{
		"name": "delete_work_order", "description": "Soft-delete a work order by id (requires user approval).",
		"parameters": map[string]any{"type": "object", "required": []string{"id"}, "properties": map[string]any{
			"id": map[string]any{"type": "string"},
		}},
	}},
}

func (a *App) aiReady() bool {
	return a.cfg.AIEnabled && a.cfg.AIBaseURL != "" && a.cfg.AIAPIKey != ""
}

func (a *App) ensureTriageConfig(ctx context.Context) AgentConfigDoc {
	var c AgentConfigDoc
	if a.db.Collection("agentconfigs").FindOne(ctx, bson.M{"name": "triage"}).Decode(&c) == nil {
		if a.aiReady() && !c.Enabled {
			c.Enabled = true
		}
		return c
	}
	c = AgentConfigDoc{
		ID: primitive.NewObjectID(), Name: "triage", Enabled: a.aiReady(), Mode: a.cfg.AITriageMode,
		AllowedFields: []string{"priority"}, DailyActionCap: 50, FlagThreshold: "high",
		WorkingHours: a.cfg.AIWorkHours, UpdatedAt: time.Now().UTC(),
	}
	_, _ = a.db.Collection("agentconfigs").InsertOne(ctx, c)
	return c
}

func (a *App) callLLM(ctx context.Context, msgs []llmMsg, tools []map[string]any, maxTok int) (string, []llmToolCall, int, int, error) {
	bodyMap := map[string]any{"model": a.cfg.AIModel, "messages": msgs, "max_tokens": maxTok, "stream": false}
	if len(tools) > 0 {
		bodyMap["tools"] = tools
		bodyMap["tool_choice"] = "auto"
	}
	raw, _ := json.Marshal(bodyMap)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.AIBaseURL+"/chat/completions", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+a.cfg.AIAPIKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "workorder-desk/2.0")
	resp, err := llmHTTP.Do(req)
	if err != nil {
		return "", nil, 0, 0, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return "", nil, 0, 0, fmt.Errorf("provider %d: %s", resp.StatusCode, string(data[:min(200, len(data))]))
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content   string        `json:"content"`
				ToolCalls []llmToolCall `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil || len(parsed.Choices) == 0 {
		return "", nil, 0, 0, fmt.Errorf("invalid llm response")
	}
	m := parsed.Choices[0].Message
	return m.Content, m.ToolCalls, parsed.Usage.PromptTokens, parsed.Usage.CompletionTokens, nil
}

func (a *App) streamLLM(ctx context.Context, msgs []llmMsg, tools []map[string]any, onToken func(string)) (string, []llmToolCall, int, int, error) {
	bodyMap := map[string]any{"model": a.cfg.AIModel, "messages": msgs, "max_tokens": 1024, "stream": true, "stream_options": map[string]bool{"include_usage": true}}
	if len(tools) > 0 {
		bodyMap["tools"] = tools
		bodyMap["tool_choice"] = "auto"
	}
	raw, _ := json.Marshal(bodyMap)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.AIBaseURL+"/chat/completions", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+a.cfg.AIAPIKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "workorder-desk/2.0")
	resp, err := llmHTTP.Do(req)
	if err != nil {
		return "", nil, 0, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return "", nil, 0, 0, fmt.Errorf("provider %d: %s", resp.StatusCode, string(b))
	}
	var full strings.Builder
	tcByIdx := map[int]*llmToolCall{}
	var inTok, outTok int
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		chunk := strings.TrimPrefix(line, "data: ")
		if chunk == "[DONE]" {
			break
		}
		var ev struct {
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Type     string `json:"type"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(chunk), &ev) != nil {
			continue
		}
		if ev.Usage != nil {
			inTok, outTok = ev.Usage.PromptTokens, ev.Usage.CompletionTokens
		}
		if len(ev.Choices) == 0 {
			continue
		}
		d := ev.Choices[0].Delta
		if d.Content != "" {
			full.WriteString(d.Content)
			onToken(d.Content)
		}
		for _, dt := range d.ToolCalls {
			tc := tcByIdx[dt.Index]
			if tc == nil {
				tc = &llmToolCall{Type: "function"}
				tcByIdx[dt.Index] = tc
			}
			if dt.ID != "" {
				tc.ID = dt.ID
			}
			if dt.Function.Name != "" {
				tc.Function.Name += dt.Function.Name
			}
			tc.Function.Arguments += dt.Function.Arguments
		}
	}
	var calls []llmToolCall
	for i := 0; i < len(tcByIdx); i++ {
		if tc := tcByIdx[i]; tc != nil {
			if tc.ID == "" {
				tc.ID = "call_" + randHex(6)
			}
			calls = append(calls, *tc)
		}
	}
	return full.String(), calls, inTok, outTok, nil
}

func (a *App) execCopilotTool(ctx context.Context, actor Actor, name string, args map[string]any) (any, error) {
	switch name {
	case "list_work_orders":
		filter := bson.M{"deletedAt": nil}
		if actor.Role != "admin" && actor.Role != "viewer" {
			filter["owner"] = actor.OID
		}
		if s, _ := args["status"].(string); validStatus(s) {
			filter["status"] = s
		}
		if p, _ := args["priority"].(string); validPriority(p) {
			filter["priority"] = p
		}
		if q, _ := args["search"].(string); strings.TrimSpace(q) != "" {
			filter["title"] = primitive.Regex{Pattern: regexp.QuoteMeta(strings.TrimSpace(q)), Options: "i"}
		}
		cur, err := a.db.Collection("workorders").Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetLimit(20))
		if err != nil {
			return nil, err
		}
		defer cur.Close(ctx)
		var docs []WorkOrderDoc
		_ = cur.All(ctx, &docs)
		out := make([]map[string]any, 0, len(docs))
		for _, d := range docs {
			out = append(out, map[string]any{"id": d.ID.Hex(), "title": d.Title, "priority": d.Priority, "status": d.Status, "version": d.Version})
		}
		return map[string]any{"count": len(out), "items": out}, nil

	case "create_work_order":
		if actor.Role == "viewer" {
			return nil, fmt.Errorf("viewer cannot create work orders")
		}
		title, _ := args["title"].(string)
		title = strings.TrimSpace(title)
		if len(title) < 3 {
			return nil, fmt.Errorf("title must be >= 3 chars")
		}
		pri, _ := args["priority"].(string)
		if !validPriority(pri) {
			pri = "medium"
		}
		st, _ := args["status"].(string)
		if !validStatus(st) {
			st = "pending"
		}
		var desc *string
		if d, ok := args["description"].(string); ok && strings.TrimSpace(d) != "" {
			t := strings.TrimSpace(d)
			desc = &t
		}
		now := time.Now().UTC()
		doc := WorkOrderDoc{ID: primitive.NewObjectID(), Title: title, Description: desc, Priority: pri, Status: st, Owner: actor.OID, Version: 1, CreatedAt: now, UpdatedAt: now}
		if _, err := a.db.Collection("workorders").InsertOne(ctx, doc); err != nil {
			return nil, err
		}
		return map[string]any{"id": doc.ID.Hex(), "title": doc.Title, "priority": doc.Priority, "status": doc.Status, "version": 1}, nil

	case "update_work_order":
		if actor.Role == "viewer" {
			return nil, fmt.Errorf("viewer cannot update work orders")
		}
		idStr, _ := args["id"].(string)
		oid, err := primitive.ObjectIDFromHex(idStr)
		if err != nil {
			return nil, fmt.Errorf("invalid work order id")
		}
		patch := bson.M{"updatedAt": time.Now().UTC()}
		if v, _ := args["title"].(string); len(strings.TrimSpace(v)) >= 3 {
			patch["title"] = strings.TrimSpace(v)
		}
		if v, ok := args["description"].(string); ok {
			patch["description"] = strings.TrimSpace(v)
		}
		if v, _ := args["priority"].(string); validPriority(v) {
			patch["priority"] = v
		}
		if v, _ := args["status"].(string); validStatus(v) {
			patch["status"] = v
		}
		pred := bson.M{"_id": oid, "deletedAt": nil}
		if actor.Role != "admin" {
			pred["owner"] = actor.OID
		}
		var upd WorkOrderDoc
		err = a.db.Collection("workorders").FindOneAndUpdate(ctx, pred, bson.M{"$set": patch, "$inc": bson.M{"version": 1}},
			options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&upd)
		if err != nil {
			return nil, fmt.Errorf("work order not found")
		}
		return map[string]any{"id": upd.ID.Hex(), "title": upd.Title, "priority": upd.Priority, "status": upd.Status, "version": upd.Version}, nil

	case "delete_work_order":
		if actor.Role == "viewer" {
			return nil, fmt.Errorf("viewer cannot delete work orders")
		}
		idStr, _ := args["id"].(string)
		oid, err := primitive.ObjectIDFromHex(idStr)
		if err != nil {
			return nil, fmt.Errorf("invalid work order id")
		}
		pred := bson.M{"_id": oid, "deletedAt": nil}
		if actor.Role != "admin" {
			pred["owner"] = actor.OID
		}
		res, err := a.db.Collection("workorders").UpdateOne(ctx, pred, bson.M{"$set": bson.M{"deletedAt": time.Now().UTC()}})
		if err != nil || res.MatchedCount == 0 {
			return nil, fmt.Errorf("work order not found")
		}
		return map[string]any{"deleted": true, "id": idStr}, nil
	}
	return nil, fmt.Errorf("unknown tool: %s", name)
}

func (a *App) handleAIListSessions(w http.ResponseWriter, r *http.Request) {
	if !a.aiReady() {
		writeErr(w, http.StatusServiceUnavailable, "AI_UNAVAILABLE", "AI provider is not configured", nil)
		return
	}
	cur, err := a.db.Collection("copilotsessions").Find(r.Context(), bson.M{"userId": actorOf(r).OID},
		options.Find().SetSort(bson.D{{Key: "updatedAt", Value: -1}}).SetLimit(20))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "INTERNAL", "Database error", nil)
		return
	}
	defer cur.Close(r.Context())
	var docs []bson.M
	_ = cur.All(r.Context(), &docs)
	items := make([]map[string]any, 0, len(docs))
	for _, d := range docs {
		id, _ := d["_id"].(primitive.ObjectID)
		uid, _ := d["userId"].(primitive.ObjectID)
		ca, _ := d["createdAt"].(primitive.DateTime)
		ua, _ := d["updatedAt"].(primitive.DateTime)
		items = append(items, map[string]any{"id": id.Hex(), "userId": uid.Hex(), "status": d["status"], "createdAt": fmtTime(ca.Time()), "updatedAt": fmtTime(ua.Time())})
	}
	writeOK(w, http.StatusOK, items)
}

func (a *App) handleAICreateSession(w http.ResponseWriter, r *http.Request) {
	if !a.aiReady() {
		writeErr(w, http.StatusServiceUnavailable, "AI_UNAVAILABLE", "AI provider is not configured", nil)
		return
	}
	now, id, uid := time.Now().UTC(), primitive.NewObjectID(), actorOf(r).OID
	_, _ = a.db.Collection("copilotsessions").InsertOne(r.Context(), bson.M{"_id": id, "userId": uid, "status": "active", "createdAt": now, "updatedAt": now})
	writeOK(w, http.StatusCreated, map[string]any{"id": id.Hex(), "userId": uid.Hex(), "status": "active", "createdAt": fmtTime(now), "updatedAt": fmtTime(now)})
}

func (a *App) handleAIMessages(w http.ResponseWriter, r *http.Request) {
	if !a.aiReady() {
		writeErr(w, http.StatusServiceUnavailable, "AI_UNAVAILABLE", "AI provider is not configured", nil)
		return
	}
	var in struct {
		Content string `json:"content"`
		History []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"history"`
	}
	if err := decodeJSON(r, &in); err != nil || strings.TrimSpace(in.Content) == "" {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "content is required", nil)
		return
	}
	actor := actorOf(r)
	fl, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	send := func(ev string, payload map[string]any) {
		payload["event"] = ev
		b, _ := json.Marshal(payload)
		_, _ = w.Write([]byte("event: " + ev + "\ndata: " + string(b) + "\n\n"))
		if fl != nil {
			fl.Flush()
		}
	}

	runID := primitive.NewObjectID()
	started := time.Now().UTC()
	msgs := []llmMsg{
		{Role: "system", Content: "You are Work Order Desk Copilot. Use the provided tools to inspect or modify work orders accurately. Keep final replies short (1-3 concise sentences, plain text, no long tables or headings)."},
	}
	for _, h := range in.History {
		if (h.Role == "user" || h.Role == "assistant") && strings.TrimSpace(h.Content) != "" {
			msgs = append(msgs, llmMsg{Role: h.Role, Content: strings.TrimSpace(h.Content)})
		}
	}
	msgs = append(msgs, llmMsg{Role: "user", Content: strings.TrimSpace(in.Content)})
	var totalIn, totalOut int
	var finalText string
	runStatus := "complete"

	for step := 0; step < 5; step++ {
		text, calls, inT, outT, err := a.streamLLM(r.Context(), msgs, copilotTools, func(tok string) {
			send("token", map[string]any{"content": tok})
		})
		totalIn += inT
		totalOut += outT
		if err != nil {
			runStatus = "error"
			send("error", map[string]any{"code": "AI_UNAVAILABLE", "message": err.Error(), "requestId": randHex(6)})
			break
		}
		finalText = text
		if len(calls) == 0 {
			break
		}
		for i := range calls {
			if strings.TrimSpace(calls[i].Function.Arguments) == "" {
				calls[i].Function.Arguments = "{}"
			}
		}
		var asstContent any = text
		if text == "" {
			asstContent = nil
		}
		msgs = append(msgs, llmMsg{Role: "assistant", Content: asstContent, ToolCalls: calls})

		for _, tc := range calls {
			args := map[string]any{}
			_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
			tcID := primitive.NewObjectID().Hex()
			send("tool_call_start", map[string]any{"toolCallId": tcID, "tool": tc.Function.Name, "args": args})

			needsApproval := tc.Function.Name != "list_work_orders"
			approved := true
			if needsApproval {
				ch := make(chan bool, 1)
				approvalMu.Lock()
				approvalChs[tcID] = ch
				approvalOwn[tcID] = actor.ID
				approvalMu.Unlock()
				exp := time.Now().UTC().Add(5 * time.Minute)
				argJSON, _ := json.Marshal(args)
				send("tool_approval_required", map[string]any{
					"toolCallId": tcID, "tool": tc.Function.Name, "args": args,
					"summary": fmt.Sprintf("%s %s", tc.Function.Name, string(argJSON)), "expiresAt": fmtTime(exp),
				})
				select {
				case approved = <-ch:
				case <-r.Context().Done():
					approved = false
				case <-time.After(5 * time.Minute):
					approved = false
					send("tool_approval_expired", map[string]any{"toolCallId": tcID})
				}
				approvalMu.Lock()
				delete(approvalChs, tcID)
				delete(approvalOwn, tcID)
				approvalMu.Unlock()
			}

			var toolRes any
			outcome := "executed"
			if !approved {
				outcome = "rejected"
				toolRes = map[string]any{"rejected": true}
			} else {
				res, err := a.execCopilotTool(r.Context(), actor, tc.Function.Name, args)
				if err != nil {
					outcome = "error"
					toolRes = map[string]any{"error": err.Error()}
				} else {
					if needsApproval {
						outcome = "approved"
					}
					toolRes = res
				}
			}
			send("tool_result", map[string]any{"toolCallId": tcID, "outcome": outcome, "result": toolRes})
			resBytes, _ := json.Marshal(toolRes)
			msgs = append(msgs, llmMsg{Role: "tool", ToolCallID: tc.ID, Name: tc.Function.Name, Content: string(resBytes)})
		}
	}

	finished := time.Now().UTC()
	_, _ = a.db.Collection("agentruns").InsertOne(r.Context(), bson.M{
		"_id": runID, "mode": "copilot", "actorId": actor.OID, "status": runStatus,
		"model": a.cfg.AIModel, "inputTokens": totalIn, "outputTokens": totalOut,
		"startedAt": started, "finishedAt": finished, "createdAt": started, "updatedAt": finished,
	})
	if runStatus == "complete" {
		send("message_done", map[string]any{"runId": runID.Hex(), "content": finalText, "inputTokens": totalIn, "outputTokens": totalOut})
	}
}

func (a *App) handleAIDecide(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in struct {
		Approve bool `json:"approve"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "approve boolean required", nil)
		return
	}
	approvalMu.Lock()
	ch := approvalChs[id]
	owner := approvalOwn[id]
	approvalMu.Unlock()
	if ch == nil || owner != actorOf(r).ID {
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "Pending approval not found", nil)
		return
	}
	select {
	case ch <- in.Approve:
	default:
	}
	st := "rejected"
	if in.Approve {
		st = "approved"
	}
	writeOK(w, http.StatusOK, map[string]any{"id": id, "status": st})
}

// ── Agent Admin (Triage Config, Manual Run, Runs) ───────────────────────────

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

func (a *App) handleAgentManualRun(w http.ResponseWriter, r *http.Request) {
	if !a.aiReady() {
		writeErr(w, http.StatusServiceUnavailable, "AI_UNAVAILABLE", "AI provider is not configured", nil)
		return
	}
	var in struct {
		WorkOrderID string `json:"workOrderId"`
	}
	_ = decodeJSON(r, &in)
	var wo WorkOrderDoc
	var err error
	if in.WorkOrderID != "" {
		oid, ok := parseOID(w, in.WorkOrderID)
		if !ok {
			return
		}
		err = a.db.Collection("workorders").FindOne(r.Context(), bson.M{"_id": oid, "deletedAt": nil}).Decode(&wo)
	} else {
		err = a.db.Collection("workorders").FindOne(r.Context(), bson.M{"deletedAt": nil},
			options.FindOne().SetSort(bson.D{{Key: "createdAt", Value: -1}})).Decode(&wo)
	}
	if err != nil {
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "No work order to triage", nil)
		return
	}
	desc := ""
	if wo.Description != nil {
		desc = *wo.Description
	}
	started := time.Now().UTC()
	content, _, inT, outT, err := a.callLLM(r.Context(), []llmMsg{
		{Role: "system", Content: `Triage this field work order. Reply ONLY with JSON: {"summary":"<=120 chars","suggestedPriority":"low|medium|high","flagForDispatcher":true|false}`},
		{Role: "user", Content: fmt.Sprintf("Title: %s\nDescription: %s\nCurrent priority: %s", wo.Title, desc, wo.Priority)},
	}, nil, 700)
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "AI_UNAVAILABLE", err.Error(), nil)
		return
	}
	var prop struct {
		Summary           string `json:"summary"`
		SuggestedPriority string `json:"suggestedPriority"`
		FlagForDispatcher bool   `json:"flagForDispatcher"`
	}
	clean := strings.TrimSpace(content)
	if s := strings.IndexByte(clean, '{'); s >= 0 {
		if e := strings.LastIndexByte(clean, '}'); e > s {
			_ = json.Unmarshal([]byte(clean[s:e+1]), &prop)
		}
	}
	if prop.Summary == "" {
		prop.Summary = "Reviewed work order: " + wo.Title
	}
	if !validPriority(prop.SuggestedPriority) {
		prop.SuggestedPriority = wo.Priority
	}
	runID, finished := primitive.NewObjectID(), time.Now().UTC()
	_, _ = a.db.Collection("agentruns").InsertOne(r.Context(), bson.M{
		"_id": runID, "mode": "autonomous", "agentName": "triage", "actorId": actorOf(r).OID,
		"status": "complete", "model": a.cfg.AIModel, "inputTokens": inT, "outputTokens": outT,
		"startedAt": started, "finishedAt": finished, "createdAt": started, "updatedAt": finished,
	})
	_, _ = a.db.Collection("triagesuggestions").InsertOne(r.Context(), bson.M{
		"workOrderId": wo.ID, "runId": runID, "summary": prop.Summary,
		"suggestedPriority": prop.SuggestedPriority, "flagForDispatcher": prop.FlagForDispatcher,
		"applied": false, "createdAt": finished, "updatedAt": finished,
	})
	writeOK(w, http.StatusOK, map[string]any{
		"outcome": "triaged", "runId": runID.Hex(), "workOrderId": wo.ID.Hex(),
		"workOrderTitle": wo.Title, "suggestion": prop,
	})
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
