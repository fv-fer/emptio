// Package metrics keeps the trust service's counters: what the two suggesters
// answered, how often the model was slow or down, and how many of its
// suggestions a seller actually kept.
//
// They are registered on the shared text-format registry (internal/pkg/health),
// so serverutil's /metrics handler exports them with no wiring — the Grafana
// panel in monitoring/grafana reads them by these exact names.
package metrics

import (
	"github.com/fv-fer/emptio/internal/pkg/health"
)

var (
	// suggestions counts every answered suggestion by source (heuristic|vision):
	// the share that came from a photograph is the first line of the panel.
	suggestions = health.NewCounterVec(
		"trust_category_suggestions_total",
		"Category suggestions served, by source (heuristic or vision).", "source")

	// accepted counts the suggestions a seller KEPT. The ratio against
	// suggestions_total is the only honest measure of whether the model helps.
	accepted = health.NewCounterVec(
		"trust_category_suggestions_accepted_total",
		"Category suggestions the seller kept, by source.", "source")

	// visionCalls counts the model being asked, by outcome (ok, timeout, error,
	// low_confidence, no_answer, cached).
	visionCalls = health.NewCounterVec(
		"trust_vision_calls_total",
		"Vision model calls, by outcome.", "outcome")

	// visionLatency is the model's own latency: p95 on the panel is how a slow
	// machine announces itself before suggestions start timing out.
	visionLatency = health.NewHistogram(
		"trust_vision_latency_seconds",
		"Time spent waiting for the vision model.",
		[]float64{0.05, 0.1, 0.25, 0.5, 1, 1.5, 2.5, 5})

	// visionUp is the health probe's answer: 1 when the model PC answers
	// /healthz, 0 when it does not. "The model machine is off" should be visible
	// on a dashboard before a seller notices.
	visionUp = health.NewGauge(
		"trust_vision_up",
		"1 when the vision model server answers /healthz, 0 otherwise.")

	// visionConfigured says whether the feature is on at all, so a panel can
	// tell "off" from "down" — two states that otherwise look identical.
	visionConfigured = health.NewGauge(
		"trust_vision_configured",
		"1 when VISION_URL is set, 0 when the feature is off.")
)

// Observe is the callback the service calls for every vision attempt. The
// "accepted:<source>" form is how an accepted suggestion is reported, because
// the acceptance is not a vision call and must not land in that histogram.
func Observe(outcome string, seconds float64) {
	if len(outcome) > 9 && outcome[:9] == "accepted:" {
		accepted.Add(outcome[9:], 1)
		return
	}
	visionCalls.Add(outcome, 1)
	if outcome != "cached" {
		visionLatency.Observe(seconds)
	}
}

// RecordSuggestion counts one served suggestion.
func RecordSuggestion(source string) { suggestions.Add(source, 1) }

// SetVisionUp records the health probe's answer.
func SetVisionUp(up bool) {
	if up {
		visionUp.Set(1)
		return
	}
	visionUp.Set(0)
}

// SetVisionConfigured says whether VISION_URL is set.
func SetVisionConfigured(configured bool) {
	if configured {
		visionConfigured.Set(1)
		return
	}
	visionConfigured.Set(0)
}
