package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"relayservice/internal/monitor"
	"relayservice/internal/storage"
)

func TestNetworkWorkspaceAuthenticationAndDeviceIsolation(t *testing.T) {
	f := newFixture(t)
	s, err := f.monitor.Save(context.Background(), "admin", monitor.ServiceInput{Name: "mihomo", Kind: monitor.KindMihomo, BaseURL: "http://127.0.0.1:9090", Enabled: true, AllowPrivate: true, Token: "network-secret-not-returned"})
	if err != nil {
		t.Fatal(err)
	}
	device := pairedToken(t, f, "network reader")
	base := "/api/v1/network/" + s.ID
	for _, section := range []string{"overview", "usage", "subscriptions", "nodes", "connections", "logs"} {
		path := base + "?section=" + section
		if w := f.call("GET", path, "", nil, "", ""); w.Code != 401 {
			t.Fatalf("anonymous %s status=%d", section, w.Code)
		}
		w := f.call("GET", path, "", nil, device.Token, "")
		want := 200
		if section == "connections" || section == "logs" {
			want = 403
		}
		if w.Code != want {
			t.Fatalf("device %s status=%d body=%s", section, w.Code, w.Body.String())
		}
		for _, hidden := range []string{"network-secret-not-returned", "127.0.0.1", "control_base_url", "has_control_token"} {
			if strings.Contains(w.Body.String(), hidden) {
				t.Fatalf("device leaked %s", hidden)
			}
		}
		if want == 200 {
			var response struct {
				Data map[string]json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			var settings map[string]any
			if err := json.Unmarshal(response.Data["settings"], &settings); err != nil || len(settings) != 2 || settings["enabled"] != true || settings["generation"] != float64(s.Generation) {
				t.Fatalf("unexpected device settings: %v (%v)", settings, err)
			}
			for _, field := range []string{"connections", "logs", "usage_groups", "usage_group_start", "usage_group_end", "settings_revision"} {
				if _, present := response.Data[field]; present {
					t.Errorf("device %s includes %s", section, field)
				}
			}
		}
	}
	for _, tc := range []struct{ method, path, body string }{
		{"GET", base + "/settings", ""},
		{"PUT", base + "/settings", fmt.Sprintf(`{"generation":%d}`, s.Generation)},
		{"POST", base + "/subscriptions/import", fmt.Sprintf(`{"generation":%d,"subscriptions":[]}`, s.Generation)},
	} {
		if w := f.call(tc.method, tc.path, tc.body, nil, device.Token, ""); w.Code != 403 {
			t.Fatalf("device accessed management: %s %d", tc.path, w.Code)
		}
	}
	for _, query := range []string{"section=bad", "hours=2", "cursor=-1", "limit=0"} {
		if w := f.call("GET", base+"?"+query, "", f.cookie, "", ""); w.Code != 400 {
			t.Fatalf("invalid query accepted: %s %d %s", query, w.Code, w.Body.String())
		}
	}
}

func TestNetworkSubscriptionPageSize(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	s, err := f.monitor.Save(ctx, "admin", monitor.ServiceInput{Name: "mihomo", Kind: monitor.KindMihomo, BaseURL: "http://127.0.0.1:9090", Enabled: true, AllowPrivate: true})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := f.monitor.NetworkView(ctx, s.ID, monitor.NetworkQuery{})
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Subscriptions = make([]monitor.NetworkSubscription, 201)
	if err := f.store.Update(ctx, func(tx storage.Tx) error { return tx.Put("network.snapshot", s.ID, snapshot) }); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]int{"": 50, "&limit=20": 20, "&limit=500": 200} {
		w := f.call("GET", "/api/v1/network/"+s.ID+"?section=subscriptions"+query, "", f.cookie, "", "")
		var response struct {
			Data monitor.NetworkView `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != 200 || len(response.Data.Subscriptions) != want || response.Data.NextCursor != fmt.Sprint(want) {
			t.Fatalf("query %q: status=%d count=%d cursor=%q err=%v", query, w.Code, len(response.Data.Subscriptions), response.Data.NextCursor, err)
		}
	}
}
