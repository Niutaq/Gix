package utilities

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFetchOpenCostAllocation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"code": 200,
			"data": [{
				"gix": {"name": "gix", "cpuCost": 0.014, "ramCost": 0.008, "totalCost": 0.022, "totalEfficiency": 0.48},
				"kube-system": {"name": "kube-system", "cpuCost": 0.015, "ramCost": 0.005, "totalCost": 0.020, "totalEfficiency": 0.35},
				"__unallocated__": {"name": "__unallocated__", "totalCost": 0.50}
			}]
		}`))
	}))
	defer srv.Close()

	ns, total, ok := fetchOpenCostAllocation(srv.Client(), srv.URL)
	if !ok {
		t.Fatalf("expected OpenCost fetch to succeed")
	}
	if len(ns) != 2 {
		t.Fatalf("got %d namespaces, want 2 (excluding __unallocated__)", len(ns))
	}
	if ns[0].Namespace != "gix" {
		t.Fatalf("top namespace = %q, want gix", ns[0].Namespace)
	}
	if total < 0.041 || total > 0.043 {
		t.Fatalf("total = %f, want ~0.042", total)
	}
}

func TestFetchFinOpsFlowAndHourly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"total_usd": 0.0058,
			"edges": [
				{"business": "app", "application": "gix", "category": "Network", "source": "app-estimator", "usd": 0.0039},
				{"business": "app", "application": "gix", "category": "Compute", "source": "app-estimator", "usd": 0.0019}
			],
			"hourly": [
				{"hour": "13:00", "usd": 0.0021},
				{"hour": "14:00", "usd": 0.0037}
			]
		}`))
	}))
	defer srv.Close()

	edges, hourly, total, ok := fetchFinOpsFlow(srv.Client(), srv.URL)
	if !ok {
		t.Fatalf("expected flow fetch to succeed")
	}
	if len(edges) != 2 || len(hourly) != 2 {
		t.Fatalf("got %d edges, %d hourly; want 2, 2", len(edges), len(hourly))
	}
	if total < 0.0057 || total > 0.0059 {
		t.Fatalf("total = %f, want ~0.0058", total)
	}
}
