package finops

import (
	"testing"
	"time"
)

func TestCalculateTaskCost_DecisionCheaperThanGenerativeLLM(t *testing.T) {
	dur := 200 * time.Millisecond
	decisionCost := DefaultRates.CalculateTaskCost(ScraperDecision, dur, 0.1, 0.125)
	llmCost := DefaultRates.CalculateTaskCost(ScraperLLM, dur, 0.1, 0.125)

	if decisionCost <= 0 {
		t.Fatalf("expected positive decision cost, got %f", decisionCost)
	}
	if decisionCost >= llmCost {
		t.Fatalf("expected decision cost (%f) < generative LLM cost (%f)", decisionCost, llmCost)
	}
}

func TestResolveLLMResourceName(t *testing.T) {
	t.Setenv("LLM_PROVIDER", "ollama")
	t.Setenv("OLLAMA_MODEL", "llama3.2")
	if got := resolveLLMResourceName(); got != "ollama/llama3.2" {
		t.Errorf("got %q, want ollama/llama3.2", got)
	}

	t.Setenv("LLM_PROVIDER", "gemini")
	t.Setenv("GEMINI_MODEL", "")
	if got := resolveLLMResourceName(); got != "gemini-3.5-flash-lite" {
		t.Errorf("got %q, want gemini-3.5-flash-lite", got)
	}

	t.Setenv("GEMINI_MODEL", "gemini-4-hydrogen")
	if got := resolveLLMResourceName(); got != "gemini-4-hydrogen" {
		t.Errorf("got %q, want gemini-4-hydrogen", got)
	}
}
