package requestfirewall

import (
	"context"
	"testing"
	"time"

	adminapi "github.com/yunloli/aiferry/api/admin"
)

func acquireBothAt(service *sRequestFirewall, input RequestInput, now time.Time) (func(), *Rejection) {
	clientRelease, rejection := service.acquireClientAt(input.ClientIP, now)
	if rejection != nil {
		return nil, rejection
	}
	apiKeyRelease, rejection := service.acquireAPIKeyAt(input.APIKeyID, now)
	if rejection != nil {
		clientRelease()
		return nil, rejection
	}
	return func() {
		apiKeyRelease()
		clientRelease()
	}, nil
}

func TestFirewallLimitsConcurrentRequestsAndReleasesSlots(t *testing.T) {
	service := New(nil)
	service.SetSettings(testSettings())
	first, rejection := acquireBothAt(service, RequestInput{ClientIP: "203.0.113.10", APIKeyID: 1}, time.Now())
	if rejection != nil {
		t.Fatalf("first request rejected: %+v", rejection)
	}
	if _, rejection = acquireBothAt(service, RequestInput{ClientIP: "203.0.113.11", APIKeyID: 2}, time.Now()); rejection == nil {
		t.Fatal("second concurrent request must be rejected by global limit")
	}
	first()
	if _, rejection = acquireBothAt(service, RequestInput{ClientIP: "203.0.113.11", APIKeyID: 2}, time.Now()); rejection != nil {
		t.Fatalf("released slot must be reusable: %+v", rejection)
	}
}

func TestFirewallLimitsRatePerAPIKeyWithoutWritingPersistentState(t *testing.T) {
	service := New(nil)
	settings := testSettings()
	settings.MaxConcurrentRequests = 10
	settings.MaxConcurrentRequestsPerIP = 10
	settings.MaxConcurrentRequestsPerKey = 10
	settings.RequestsPerMinutePerIP = 2
	settings.RequestsPerMinutePerAPIKey = 2
	service.SetSettings(settings)
	now := time.Now()
	for range 2 {
		release, rejection := acquireBothAt(service, RequestInput{ClientIP: "203.0.113.10", APIKeyID: 1}, now)
		if rejection != nil {
			t.Fatalf("allowed request rejected: %+v", rejection)
		}
		release()
	}
	if _, rejection := acquireBothAt(service, RequestInput{ClientIP: "203.0.113.11", APIKeyID: 1}, now); rejection == nil || rejection.RetryAfter < 1 {
		t.Fatalf("API key rate limit was not enforced: %+v", rejection)
	}
	clientRel, rejection := service.AcquireClient(context.Background(), RequestInput{ClientIP: "203.0.113.11"})
	if rejection != nil {
		t.Fatalf("client admission failed: %+v", rejection)
	}
	defer clientRel()
	if keyRel, rejection := service.AcquireAPIKey(RequestInput{APIKeyID: 2}); rejection != nil {
		t.Fatalf("different API key should have an independent bucket: %+v", rejection)
	} else {
		keyRel()
	}
}

func TestFirewallLimitsUnauthenticatedRequestsByClient(t *testing.T) {
	service := New(nil)
	settings := testSettings()
	settings.MaxConcurrentRequests = 1
	settings.MaxConcurrentRequestsPerIP = 1
	service.SetSettings(settings)
	now := time.Now()
	release, rejection := service.acquireClientAt("203.0.113.10", now)
	if rejection != nil {
		t.Fatalf("first client request rejected: %+v", rejection)
	}
	if _, rejection = service.acquireClientAt("203.0.113.11", now); rejection == nil {
		t.Fatal("second unauthenticated request must be rejected by the global limit")
	}
	release()
}

func TestFirewallKeyAdmissionDoesNotDuplicateClientLimits(t *testing.T) {
	service := New(nil)
	service.SetSettings(testSettings())
	now := time.Now()
	clientRelease, rejection := service.acquireClientAt("203.0.113.10", now)
	if rejection != nil {
		t.Fatalf("client admission rejected: %+v", rejection)
	}
	apiKeyRelease, rejection := service.acquireAPIKeyAt(1, now)
	if rejection != nil {
		t.Fatalf("API key admission must not consume global or IP slots twice: %+v", rejection)
	}
	apiKeyRelease()
	clientRelease()
}

func TestFirewallCanBeDisabled(t *testing.T) {
	service := New(nil)
	settings := testSettings()
	settings.Enabled = false
	service.SetSettings(settings)
	for range 3 {
		clientRel, rejection := service.AcquireClient(context.Background(), RequestInput{ClientIP: "203.0.113.10"})
		if rejection != nil {
			t.Fatalf("disabled firewall rejected client request: %+v", rejection)
		}
		keyRel, rejection := service.AcquireAPIKey(RequestInput{APIKeyID: 1})
		if rejection != nil {
			clientRel()
			t.Fatalf("disabled firewall rejected key request: %+v", rejection)
		}
		keyRel()
		clientRel()
	}
}

func testSettings() adminapi.RequestFirewallSettingsInput {
	return adminapi.RequestFirewallSettingsInput{
		Enabled: true, MaxConcurrentRequests: 1, MaxConcurrentRequestsPerIP: 1, MaxConcurrentRequestsPerKey: 1,
		RequestsPerMinutePerIP: 10, RequestsPerMinutePerAPIKey: 10,
	}
}
