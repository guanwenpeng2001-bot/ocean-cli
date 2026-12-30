package schema

import (
	"testing"
)

func TestCatalogLoadsAll386Endpoints(t *testing.T) {
	cat, err := Load()
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	if cat.EndpointCount < 350 {
		t.Fatalf("expected >= 350 embedded AD endpoints, got %d", cat.EndpointCount)
	}
	if len(cat.Endpoints) != cat.EndpointCount {
		t.Fatalf("EndpointCount mismatch: header=%d actual=%d", cat.EndpointCount, len(cat.Endpoints))
	}
	if len(cat.Models) < 500 {
		t.Fatalf("expected >= 500 embedded models, got %d", len(cat.Models))
	}

	// Verify critical v3.0 & v2 Game UA endpoints are present and resolvable
	mustExist := []string{
		"project.create.v3.0",
		"project.list.v3.0",
		"project.budget.update.v3.0",
		"promotion.create.v3.0",
		"promotion.list.v3.0",
		"promotion.update.v3.0",
		"/open_api/2/file/video/ad/",
		"/open_api/2/file/material/bind/",
		"/open_api/2/advertiser/fund/get/",
		"/open_api/2/event_manager/track_url/create/",
	}
	for _, q := range mustExist {
		ep, cands := cat.Find(q)
		if ep == nil {
			t.Errorf("expected endpoint %q to resolve, got nil (candidates=%d)", q, len(cands))
		}
	}

	// Verify ExpandEndpoint expands nested models for project.create.v3.0
	ep, _ := cat.Find("project.create.v3.0")
	if ep == nil {
		t.Fatal("project.create.v3.0 not found")
	}
	expanded := cat.ExpandEndpoint(ep, 3)
	if expanded["body"] == nil {
		t.Errorf("expected expanded body model for project.create.v3.0")
	}
	if expanded["models"] == nil {
		t.Errorf("expected nested models map for project.create.v3.0")
	}
}
