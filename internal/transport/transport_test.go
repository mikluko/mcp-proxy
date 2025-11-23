package transport

import (
	"testing"
)

func TestParseStrategy(t *testing.T) {
	tests := []struct {
		input    string
		expected Strategy
	}{
		{"http-first", StrategyHTTPFirst},
		{"sse-first", StrategySSEFirst},
		{"http-only", StrategyHTTPOnly},
		{"sse-only", StrategySSEOnly},
		{"", StrategyHTTPFirst},          // default
		{"invalid", StrategyHTTPFirst},   // default for unknown
		{"HTTP-FIRST", StrategyHTTPFirst}, // case-sensitive, returns default
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := ParseStrategy(tt.input)
			if got != tt.expected {
				t.Errorf("ParseStrategy(%q) = %v, want %v", tt.input, got, tt.expected)
			}
		})
	}
}

func TestStrategy_String(t *testing.T) {
	tests := []struct {
		strategy Strategy
		expected string
	}{
		{StrategyHTTPFirst, "http-first"},
		{StrategySSEFirst, "sse-first"},
		{StrategyHTTPOnly, "http-only"},
		{StrategySSEOnly, "sse-only"},
	}

	for _, tt := range tests {
		t.Run(string(tt.strategy), func(t *testing.T) {
			if string(tt.strategy) != tt.expected {
				t.Errorf("Strategy = %q, want %q", tt.strategy, tt.expected)
			}
		})
	}
}
