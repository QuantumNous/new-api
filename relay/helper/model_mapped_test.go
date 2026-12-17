package helper

import (
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

func TestMatchWildcard(t *testing.T) {
	tests := []struct {
		name      string
		pattern   string
		modelName string
		expected  bool
	}{
		// Exact match
		{"exact match", "gpt-4", "gpt-4", true},
		{"exact no match", "gpt-4", "gpt-3.5", false},

		// Prefix wildcard (prefix*)
		{"prefix wildcard match", "gpt-*", "gpt-4", true},
		{"prefix wildcard match long", "gpt-*", "gpt-4-turbo", true},
		{"prefix wildcard no match", "gpt-*", "claude-3", false},
		{"prefix wildcard exact prefix", "Pro/*", "Pro/deepseek-ai/DeepSeek-R1", true},

		// Suffix wildcard (*suffix)
		{"suffix wildcard match", "*-turbo", "gpt-4-turbo", true},
		{"suffix wildcard match deepseek", "*DeepSeek-R1", "Pro/deepseek-ai/DeepSeek-R1", true},
		{"suffix wildcard no match", "*-turbo", "gpt-4", false},

		// Contains wildcard (*contains*)
		{"contains wildcard match", "*deepseek*", "Pro/deepseek-ai/DeepSeek-R1", true},
		{"contains wildcard match middle", "*turbo*", "gpt-4-turbo-preview", true},
		{"contains wildcard no match", "*claude*", "gpt-4", false},
		{"single star matches all", "*", "anything", true},

		// No wildcard
		{"no wildcard exact", "model", "model", true},
		{"no wildcard no match", "model", "different", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := matchWildcard(tt.pattern, tt.modelName)
			if result != tt.expected {
				t.Errorf("matchWildcard(%q, %q) = %v, expected %v",
					tt.pattern, tt.modelName, result, tt.expected)
			}
		})
	}
}

func TestApplyWildcardReplacement(t *testing.T) {
	tests := []struct {
		name      string
		pattern   string
		modelName string
		target    string
		expected  string
	}{
		// No wildcard in target
		{"no wildcard in target", "gpt-*", "gpt-4", "claude-3", "claude-3"},

		// Prefix pattern with wildcard target
		{"prefix pattern with wildcard target", "Pro/*", "Pro/deepseek-ai/DeepSeek-R1", "*", "deepseek-ai/DeepSeek-R1"},
		{"prefix pattern specific replacement", "old-*", "old-model-v2", "new-*", "new-model-v2"},

		// Suffix pattern with wildcard target
		{"suffix pattern with wildcard target", "*-old", "model-old", "*-new", "model-new"},

		// Contains pattern
		{"contains pattern", "*middle*", "prefix-middle-suffix", "*", "prefix-middle-suffix"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := applyWildcardReplacement(tt.pattern, tt.modelName, tt.target)
			if result != tt.expected {
				t.Errorf("applyWildcardReplacement(%q, %q, %q) = %q, expected %q",
					tt.pattern, tt.modelName, tt.target, result, tt.expected)
			}
		})
	}
}

func TestFindMappedModel(t *testing.T) {
	tests := []struct {
		name          string
		jsonStr       string
		modelName     string
		expectedModel string
		expectedFound bool
	}{
		{
			name:          "exact match string value",
			jsonStr:       `{"gpt-3.5-turbo": "gpt-3.5-turbo-0125"}`,
			modelName:     "gpt-3.5-turbo",
			expectedModel: "gpt-3.5-turbo-0125",
			expectedFound: true,
		},
		{
			name:          "wildcard prefix match",
			jsonStr:       `{"Pro/*": "deepseek-r1"}`,
			modelName:     "Pro/deepseek-ai/DeepSeek-R1",
			expectedModel: "deepseek-r1",
			expectedFound: true,
		},
		{
			name:          "wildcard with replacement",
			jsonStr:       `{"Pro/*": "*"}`,
			modelName:     "Pro/deepseek-ai/DeepSeek-R1",
			expectedModel: "deepseek-ai/DeepSeek-R1",
			expectedFound: true,
		},
		{
			name:          "no match",
			jsonStr:       `{"gpt-4": "gpt-4-turbo"}`,
			modelName:     "claude-3",
			expectedModel: "",
			expectedFound: false,
		},
		{
			name:          "exact match takes priority over wildcard",
			jsonStr:       `{"gpt-*": "generic-gpt", "gpt-4": "gpt-4-turbo"}`,
			modelName:     "gpt-4",
			expectedModel: "gpt-4-turbo",
			expectedFound: true,
		},
		{
			name:          "array value is skipped by findMappedModel",
			jsonStr:       `{"DeepSeek-R1": ["Pro/deepseek-ai/DeepSeek-R1", "deepseek-ai/DeepSeek-R1"]}`,
			modelName:     "DeepSeek-R1",
			expectedModel: "",
			expectedFound: false,
		},
		{
			name:          "order preserved - first match wins",
			jsonStr:       `{"gpt-*": "first-match", "*-turbo": "second-match"}`,
			modelName:     "gpt-4-turbo",
			expectedModel: "first-match",
			expectedFound: true,
		},
		{
			name:          "order preserved - second pattern first in json",
			jsonStr:       `{"*-turbo": "turbo-match", "gpt-*": "gpt-match"}`,
			modelName:     "gpt-4-turbo",
			expectedModel: "turbo-match",
			expectedFound: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, found := findMappedModel(tt.jsonStr, tt.modelName)
			if found != tt.expectedFound {
				t.Errorf("findMappedModel() found = %v, expected %v", found, tt.expectedFound)
			}
			if result != tt.expectedModel {
				t.Errorf("findMappedModel() = %q, expected %q", result, tt.expectedModel)
			}
		})
	}
}

func TestTryArrayMapping(t *testing.T) {
	// One-to-many: requesting the unified name must pick a candidate from the array.
	t.Run("exact unified name picks a random candidate", func(t *testing.T) {
		jsonStr := `{"DeepSeek-R1": ["Pro/deepseek-ai/DeepSeek-R1", "deepseek-ai/DeepSeek-R1"]}`
		valid := map[string]bool{
			"Pro/deepseek-ai/DeepSeek-R1": true,
			"deepseek-ai/DeepSeek-R1":     true,
		}
		for i := 0; i < 100; i++ {
			info := &relaycommon.RelayInfo{OriginModelName: "DeepSeek-R1"}
			if !tryArrayMapping(jsonStr, info) {
				t.Fatalf("iteration %d: expected match, got no match", i)
			}
			if !info.IsModelMapped {
				t.Fatalf("iteration %d: IsModelMapped should be true", i)
			}
			if !valid[info.UpstreamModelName] {
				t.Fatalf("iteration %d: picked %q not in candidate set", i, info.UpstreamModelName)
			}
		}
	})

	t.Run("wildcard key matches requested name", func(t *testing.T) {
		jsonStr := `{"deepseek-*": ["candidate-a", "candidate-b"]}`
		info := &relaycommon.RelayInfo{OriginModelName: "deepseek-r1"}
		if !tryArrayMapping(jsonStr, info) {
			t.Fatalf("expected wildcard match")
		}
		got := info.UpstreamModelName
		if got != "candidate-a" && got != "candidate-b" {
			t.Fatalf("picked %q not in candidate set", got)
		}
	})

	t.Run("no match when unified name differs", func(t *testing.T) {
		jsonStr := `{"DeepSeek-R1": ["candidate-a"]}`
		info := &relaycommon.RelayInfo{OriginModelName: "gpt-4"}
		if tryArrayMapping(jsonStr, info) {
			t.Fatalf("expected no match")
		}
		if info.IsModelMapped {
			t.Fatalf("IsModelMapped should remain false")
		}
	})

	t.Run("empty array yields no match", func(t *testing.T) {
		jsonStr := `{"DeepSeek-R1": []}`
		info := &relaycommon.RelayInfo{OriginModelName: "DeepSeek-R1"}
		if tryArrayMapping(jsonStr, info) {
			t.Fatalf("expected no match for empty array")
		}
	})
}

func TestResolveChainMapping(t *testing.T) {
	t.Run("simple chain A->B", func(t *testing.T) {
		jsonStr := `{"A": "B"}`
		info := &relaycommon.RelayInfo{OriginModelName: "A"}
		if err := resolveChainMapping(jsonStr, info); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if info.UpstreamModelName != "B" || !info.IsModelMapped {
			t.Fatalf("got %q mapped=%v, want B true", info.UpstreamModelName, info.IsModelMapped)
		}
	})

	t.Run("chain A->B->C resolves to C", func(t *testing.T) {
		jsonStr := `{"A": "B", "B": "C"}`
		info := &relaycommon.RelayInfo{OriginModelName: "A"}
		if err := resolveChainMapping(jsonStr, info); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if info.UpstreamModelName != "C" || !info.IsModelMapped {
			t.Fatalf("got %q mapped=%v, want C true", info.UpstreamModelName, info.IsModelMapped)
		}
	})

	t.Run("cycle A->B->A returns error", func(t *testing.T) {
		jsonStr := `{"A": "B", "B": "A"}`
		info := &relaycommon.RelayInfo{OriginModelName: "A"}
		if err := resolveChainMapping(jsonStr, info); err == nil {
			t.Fatalf("expected cycle error, got nil")
		}
	})

	t.Run("self mapping at start means no mapping", func(t *testing.T) {
		jsonStr := `{"A": "A"}`
		info := &relaycommon.RelayInfo{OriginModelName: "A"}
		if err := resolveChainMapping(jsonStr, info); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if info.IsModelMapped {
			t.Fatalf("self mapping should not mark mapped")
		}
	})

	t.Run("no mapping leaves model unchanged", func(t *testing.T) {
		jsonStr := `{"X": "Y"}`
		info := &relaycommon.RelayInfo{OriginModelName: "A"}
		if err := resolveChainMapping(jsonStr, info); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if info.IsModelMapped || info.UpstreamModelName != "" {
			t.Fatalf("got mapped=%v upstream=%q, want false empty", info.IsModelMapped, info.UpstreamModelName)
		}
	})
}
