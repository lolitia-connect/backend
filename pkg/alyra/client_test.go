package alyra

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAlyraClientUsesAPIKeyAndPagesResults(t *testing.T) {
	apiKey := strings.Repeat("a", 48)
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/proxy/api/v1/services" || r.Header.Get("Authorization") != "Bearer "+apiKey {
			t.Errorf("unexpected request path or authentication")
		}
		calls++
		rows := []Service{{ID: "last"}}
		if r.URL.Query().Get("offset") == "0" {
			rows = make([]Service, 500)
		}
		_ = json.NewEncoder(w).Encode(rows)
	}))
	defer server.Close()
	client, err := New(server.URL+"/proxy/api/v1/", apiKey)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := client.Services(context.Background())
	if err != nil || len(rows) != 501 || calls != 2 {
		t.Fatalf("pagination: rows=%d calls=%d error=%v", len(rows), calls, err)
	}
	if _, err := New(server.URL, "nkp_"+strings.Repeat("b", 48)); err != nil {
		t.Fatalf("legacy API key was rejected: %v", err)
	}
	if _, err := New(server.URL, "nkp_test"); err == nil {
		t.Fatal("malformed API key was accepted")
	}
}

func TestAlyraClientRejectsRedirectsAndRedactsRemoteErrors(t *testing.T) {
	redirected := false
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected = true }))
	defer destination.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, destination.URL, http.StatusFound) }))
	defer server.Close()
	apiKey := strings.Repeat("a", 48)
	client, _ := New(server.URL, apiKey)
	if err := client.Check(context.Background()); err == nil || redirected || strings.Contains(err.Error(), "nkp_secret") {
		t.Fatalf("unsafe redirect handling: %v", err)
	}
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":"nkp_secret from upstream"}`)
	})
	if err := client.Check(context.Background()); err == nil || strings.Contains(err.Error(), "nkp_secret") {
		t.Fatalf("unsafe error: %v", err)
	}
}

func TestServiceCarriesConfiguredEntryGroupAndTargetType(t *testing.T) {
	var service Service
	if err := json.Unmarshal([]byte(`{"id":"l4s-1","l4EntryGroupId":"group-fixed","targetType":"nat_gateway"}`), &service); err != nil {
		t.Fatal(err)
	}
	if service.EntryGroupID != "group-fixed" || service.TargetType != TargetTypeNatGateway {
		t.Fatalf("service metadata was not decoded: %+v", service)
	}
}

func TestServiceProxyPatchIsConditionalAndScoped(t *testing.T) {
	ctx := t.Context()
	patches := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/services/svc-1":
			fmt.Fprint(w, `{"id":"svc-1","proxyProtocolV2":true,"includeSvcId":false,"proxyProtocolReady":true,"proxyProtocolSupported":true}`)
		case "PATCH /api/user/services/svc-1":
			patches++
			var body map[string]bool
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			for key, want := range map[string]bool{"proxyProtocolV2": false, "includeSvcId": false, "expectedProxyProtocolV2": true, "expectedIncludeSvcId": false} {
				if got, ok := body[key]; !ok || got != want || len(body) != 4 {
					t.Errorf("incorrect conditional patch: %+v", body)
				}
			}
			fmt.Fprint(w, `{"ok":true}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	client, err := New(server.URL, strings.Repeat("a", 48))
	if err != nil {
		t.Fatal(err)
	}
	service, err := client.Service(ctx, "svc-1")
	if err != nil || !service.ProxyProtocolV2 || service.IncludeSvcID || !service.ProxyProtocolReady || !service.ProxyProtocolSupported {
		t.Fatalf("service = %+v, %v", service, err)
	}
	on, off := true, false
	before := ServicePatch{ProxyProtocolV2: &on, IncludeSvcID: &off}
	disable := ServicePatch{ProxyProtocolV2: &off, IncludeSvcID: &off}
	if err := client.UpdateService(ctx, service.ID, before, disable); err != nil {
		t.Fatal(err)
	}
	if err := client.UpdateService(ctx, service.ID, disable, before); err == nil || patches != 1 {
		t.Fatalf("accepted stale expected settings: patches=%d err=%v", patches, err)
	}
}

func TestSessionEndpointRejectsInactiveAndWildcardAndPreservesIPv6(t *testing.T) {
	valid := Session{Status: "active", ListenAddr: "[2001:db8::1]:1234", AllocatedPort: 1234}
	host, port, err := valid.Endpoint()
	if err != nil || host != "2001:db8::1" || port != 1234 {
		t.Fatalf("IPv6 endpoint: %q %d %v", host, port, err)
	}
	for _, session := range []Session{
		{Status: "ended", NodeHost: "entry.example.com", AllocatedPort: 80},
		{Status: "active", NodeHost: "0.0.0.0", AllocatedPort: 80},
		{Status: "active", NodeHost: "::", AllocatedPort: 80},
		{Status: "active", NodeHost: "entry.example.com", AllocatedPort: 65536},
		{Status: "active", ListenAddr: "entry.example.com:80", AllocatedPort: 81},
	} {
		if _, _, err := session.Endpoint(); err == nil {
			t.Errorf("accepted unusable session %+v", session)
		}
	}
}
