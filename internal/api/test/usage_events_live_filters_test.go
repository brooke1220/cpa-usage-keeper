package test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	api "cpa-usage-keeper/internal/api"
	"cpa-usage-keeper/internal/entities"
	"cpa-usage-keeper/internal/ingest"
	"cpa-usage-keeper/internal/repository"
	"cpa-usage-keeper/internal/service"
)

func TestUsageEventsLiveFiltersMatchListAndCheckpointUnmatchedIDs(t *testing.T) {
	db := openAPITestDatabase(t)
	now := time.Now()
	if err := repository.SyncCPAAPIKeys(db, []string{"sk-live-keep", "sk-live-other"}, now); err != nil {
		t.Fatal(err)
	}
	liveTestInsert(t, db, []entities.UsageEvent{
		{Timestamp: now.Add(-time.Minute), APIGroupKey: "sk-live-keep", Model: "match", AuthIndex: "identity-a", AuthType: "oauth", Failed: true},
		{Timestamp: now.Add(-time.Minute), APIGroupKey: "sk-live-keep", Model: "match", AuthIndex: "identity-b", AuthType: "oauth", Failed: true},
		{Timestamp: now.Add(-time.Minute), APIGroupKey: "sk-live-other", Model: "match", AuthIndex: "identity-a", AuthType: "oauth", Failed: true},
		{Timestamp: now.Add(-time.Minute), APIGroupKey: "sk-live-keep", Model: "match", AuthIndex: "identity-a", AuthType: "oauth", Failed: false},
		{Timestamp: now.Add(-time.Minute), APIGroupKey: "sk-live-keep", Model: "match", AuthIndex: "identity-a", AuthType: "apikey", Failed: true},
		{Timestamp: now.Add(-25 * time.Hour), APIGroupKey: "sk-live-keep", Model: "match", AuthIndex: "identity-a", AuthType: "oauth", Failed: true},
	})
	notifier := service.NewUsageEventsNotifier()
	provider := service.NewUsageService(db, emptyPricingCatalogForTest())
	keys := service.NewCPAAPIKeyService(db)
	router := api.NewRouter(nil, nil, provider, nil, api.AuthConfig{}, nil, "", api.OptionalProviders{UsageEventsLive: notifier, CPAAPIKeys: keys})
	server := httptest.NewServer(router)
	defer server.Close()
	query := "?range=24h&page_size=20&cursor_mode=true&api_key_id=1&model=match&source=identity-a&auth_type=1&result=failed"
	listed := serveAPIGet(router, "/api/v1/usage/events"+query)
	if listed.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", listed.Code, listed.Body.String())
	}
	var list struct {
		Events []map[string]any `json:"events"`
	}
	if err := json.Unmarshal(listed.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	resp, reader := liveTestConnect(t, &http.Client{Timeout: 5 * time.Second}, server.URL+"/api/v1/usage/events/live"+query, nil)
	defer resp.Body.Close()
	snap := liveTestReadKind(t, reader, "snapshot")
	liveEvents, _ := json.Marshal(snap.data["events"])
	listEvents, _ := json.Marshal(list.Events)
	if len(list.Events) != 1 || string(liveEvents) != string(listEvents) || strings.Contains(string(liveEvents), "sk-live-keep") {
		t.Fatalf("live/list filter or redaction mismatch: live=%s list=%s", liveEvents, listEvents)
	}
	unmatched := liveTestInsert(t, db, []entities.UsageEvent{{Timestamp: now.Add(-time.Minute), APIGroupKey: "sk-live-keep", Model: "other", AuthIndex: "identity-a", AuthType: "oauth", Failed: true}})
	notifier.NotifyUsageEventsCommitted(unmatched)
	for {
		frame := readLiveTestFrame(t, reader)
		if frame.kind == "append" {
			t.Fatalf("unmatched event sent as append: %+v", frame)
		}
		if frame.kind == "checkpoint" {
			break
		}
	}
	matched := liveTestInsert(t, db, []entities.UsageEvent{{Timestamp: now.Add(-time.Minute), APIGroupKey: "sk-live-keep", Model: "match", AuthIndex: "identity-a", AuthType: "oauth", Failed: true}})
	notifier.NotifyUsageEventsCommitted(matched)
	frame := liveTestReadKind(t, reader, "append")
	rows := frame.data["events"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["id"] != fmt.Sprint(matched[0].ID) {
		t.Fatalf("filtered checkpoint did not advance to matched event: %+v", frame.data)
	}
}

func TestUsageEventsLivePreservesPushSourceFilterAndDisplayName(t *testing.T) {
	db := openAPITestDatabase(t)
	ctx := context.Background()
	sources, err := ingest.NewSources(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	chosen, err := sources.Create(ctx, "Remote CPA A")
	if err != nil {
		t.Fatal(err)
	}
	other, err := sources.Create(ctx, "Remote CPA B")
	if err != nil {
		t.Fatal(err)
	}
	receiver, err := ingest.New(db, sources)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(-time.Minute)
	liveTestInsert(t, db, []entities.UsageEvent{
		{Timestamp: now, Model: "chosen", SourceID: chosen.SourceID},
		{Timestamp: now, Model: "other", SourceID: other.SourceID},
		{Timestamp: now, Model: "local"},
	})
	notifier := service.NewUsageEventsNotifier()
	provider := service.NewUsageService(db, emptyPricingCatalogForTest())
	router := api.NewRouter(nil, nil, provider, nil, api.AuthConfig{}, nil, "", api.OptionalProviders{Ingest: receiver, UsageEventsLive: notifier})
	query := "?range=24h&page_size=20&cursor_mode=true&source=" + url.QueryEscape("push-source:"+chosen.SourceID)
	baseline := serveAPIGet(router, "/api/v1/usage/events"+query+"&include_live=1")
	var snapshot struct {
		Events []map[string]any `json:"events"`
		Cursor string           `json:"live_cursor"`
	}
	if err := json.Unmarshal(baseline.Body.Bytes(), &snapshot); err != nil || baseline.Code != http.StatusOK || snapshot.Cursor == "" {
		t.Fatalf("filtered baseline status=%d body=%s err=%v", baseline.Code, baseline.Body.String(), err)
	}
	assertSource := func(rows []map[string]any, model string) {
		t.Helper()
		if len(rows) != 1 || rows[0]["source_id"] != chosen.SourceID || rows[0]["source_name"] != chosen.Name || rows[0]["model"] != model {
			t.Fatalf("unexpected rows for source %s: %+v", chosen.SourceID, rows)
		}
	}
	assertSource(snapshot.Events, "chosen")

	reused := serveAPIGet(router, "/api/v1/usage/events/live?range=24h&source="+url.QueryEscape("push-source:"+other.SourceID)+"&live_cursor="+url.QueryEscape(snapshot.Cursor))
	if reused.Code != http.StatusBadRequest {
		t.Fatalf("cursor from another push source accepted: status=%d body=%s", reused.Code, reused.Body.String())
	}
	server := httptest.NewServer(router)
	defer server.Close()
	resp, reader := liveTestConnect(t, &http.Client{Timeout: 5 * time.Second}, server.URL+"/api/v1/usage/events/live"+query+"&live_cursor="+url.QueryEscape(snapshot.Cursor), nil)
	defer resp.Body.Close()
	liveTestReadKind(t, reader, "ready")
	inserted := liveTestInsert(t, db, []entities.UsageEvent{
		{Timestamp: now, Model: "other-next", SourceID: other.SourceID},
		{Timestamp: now, Model: "chosen-next", SourceID: chosen.SourceID},
	})
	notifier.NotifyUsageEventsCommitted(inserted)
	frame := liveTestReadKind(t, reader, "append")
	rows := frame.data["events"].([]any)
	if len(rows) != 1 {
		t.Fatalf("unexpected appended events: %+v", rows)
	}
	assertSource([]map[string]any{rows[0].(map[string]any)}, "chosen-next")
}
