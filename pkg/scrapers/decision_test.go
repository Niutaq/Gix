package scrapers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
)

func TestHasCurrencyToken(t *testing.T) {
	tests := []struct {
		text string
		code string
		want bool
	}{
		{"EUR 4.25 4.30", "EUR", true},
		{"1 EUR = 4.25 PLN", "EUR", true},
		{"Kroner DKK 0.56 0.58", "RON", false},
		{"Kroner DKK 0.56 0.58", "DKK", true},
		{"(USD) 3.90 / 3.98", "USD", true},
		{"EUROPA", "EUR", false},
		{"", "EUR", false},
	}

	for _, tc := range tests {
		if got := hasCurrencyToken(tc.text, tc.code); got != tc.want {
			t.Errorf("hasCurrencyToken(%q, %q) = %v, want %v", tc.text, tc.code, got, tc.want)
		}
	}
}

func TestEvaluateCantorPage_GatekeeperSkipsStaticCard(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "test-key" {
			t.Errorf("expected x-goog-api-key header, got %q", r.Header.Get("x-goog-api-key"))
		}
		var req DecisionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("failed to decode request: %v", err)
		}
		if req.Model != GeminiDecisionModel {
			t.Errorf("model = %q, want %q", req.Model, GeminiDecisionModel)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"answers": {
				"has_live_rates": {"type": "noul", "noul": 0.05, "confidence": 0.95},
				"rate_unit_scale": {"type": "choice", "choice": "unknown", "confidence": 0.91}
			}
		}`))
	}))
	defer srv.Close()

	origEndpoint := geminiDecisionsEndpoint
	geminiDecisionsEndpoint = srv.URL
	defer func() { geminiDecisionsEndpoint = origEndpoint }()

	t.Setenv("GEMINI_API_KEY", "test-key")
	t.Setenv("GIX_DECISION_ENABLED", "1")

	doc, err := goquery.NewDocumentFromReader(strings.NewReader(`<html><body><h1>Kantor Centrum</h1><p>Zapraszamy ul. Dluga 5, otwarte 9-17.</p></body></html>`))
	if err != nil {
		t.Fatal(err)
	}

	triage, err := EvaluateCantorPage(context.Background(), doc)
	if err != nil {
		t.Fatalf("EvaluateCantorPage error: %v", err)
	}
	if !triage.SkipGenerativeLLM {
		t.Fatalf("expected SkipGenerativeLLM=true for static business card, got %+v", triage)
	}
	if triage.HasLiveRates {
		t.Fatalf("expected HasLiveRates=false, got true")
	}
}

func TestSelectBestRateCandidate_PicksRetailCandidate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"answers": {
				"best_pair": {
					"type": "choice",
					"choice": "opt_1",
					"probabilities": {"opt_0": 0.08, "opt_1": 0.90, "unclear": 0.02},
					"confidence": 0.90
				}
			}
		}`))
	}))
	defer srv.Close()

	origEndpoint := geminiDecisionsEndpoint
	geminiDecisionsEndpoint = srv.URL
	defer func() { geminiDecisionsEndpoint = origEndpoint }()

	t.Setenv("GEMINI_API_KEY", "test-key")
	t.Setenv("GIX_DECISION_ENABLED", "1")

	doc, err := goquery.NewDocumentFromReader(strings.NewReader(`<html><body>Hurt: EUR 4.28 4.29 | Detal: EUR 4.24 4.31</body></html>`))
	if err != nil {
		t.Fatal(err)
	}

	candidates := []HeuristicResult{
		{ScrapeResult: ScrapeResult{BuyRate: "4.2800", SellRate: "4.2900"}},
		{ScrapeResult: ScrapeResult{BuyRate: "4.2400", SellRate: "4.3100"}},
	}

	picked, ok := SelectBestRateCandidate(context.Background(), doc, "EUR", candidates)
	if !ok {
		t.Fatalf("expected SelectBestRateCandidate to succeed")
	}
	if picked.BuyRate != "4.2400" || picked.SellRate != "4.3100" {
		t.Fatalf("picked = %s/%s, want 4.2400/4.3100", picked.BuyRate, picked.SellRate)
	}
	if picked.UsedScraperType != "decision" {
		t.Fatalf("UsedScraperType = %q, want %q", picked.UsedScraperType, "decision")
	}
}

func TestCallGemini_InteractionsAPI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req geminiInteractionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("failed to decode request: %v", err)
		}
		if req.Model != "gemini-3.5-flash-lite" {
			t.Errorf("model = %q, want gemini-3.5-flash-lite", req.Model)
		}
		if req.Store {
			t.Errorf("expected store=false")
		}
		if req.ResponseFormat == nil || req.ResponseFormat.MIMEType != "application/json" {
			t.Errorf("expected structured JSON response_format, got %+v", req.ResponseFormat)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id": "int_test",
			"steps": [
				{
					"type": "model_output",
					"content": [
						{"type": "text", "text": "{\"buy\":\"4.2500\",\"sell\":\"4.3000\"}"}
					]
				}
			]
		}`))
	}))
	defer srv.Close()

	origEndpoint := geminiInteractionsEndpoint
	geminiInteractionsEndpoint = srv.URL
	defer func() { geminiInteractionsEndpoint = origEndpoint }()

	t.Setenv("GEMINI_API_KEY", "test-key")
	t.Setenv("GEMINI_MODEL", "")

	out, err := callGemini(context.Background(), "extract EUR", true)
	if err != nil {
		t.Fatalf("callGemini failed: %v", err)
	}
	if out != `{"buy":"4.2500","sell":"4.3000"}` {
		t.Fatalf("unexpected output: %q", out)
	}
}
