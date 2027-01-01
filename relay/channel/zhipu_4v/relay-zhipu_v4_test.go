package zhipu_4v

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRequestOpenAI2Zhipu(t *testing.T) {
	tests := []struct {
		name    string
		request dto.GeneralOpenAIRequest
		want    map[string]any
		absent  []string
	}{
		{
			name:    "json_object output reaches the upstream",
			request: dto.GeneralOpenAIRequest{Model: "glm-4-flash", ResponseFormat: &dto.ResponseFormat{Type: "json_object"}},
			want:    map[string]any{"response_format": map[string]any{"type": "json_object"}},
		},
		{
			name:    "text output reaches the upstream",
			request: dto.GeneralOpenAIRequest{Model: "glm-4-flash", ResponseFormat: &dto.ResponseFormat{Type: "text"}},
			want:    map[string]any{"response_format": map[string]any{"type": "text"}},
		},
		{
			name:    "an absent response_format stays absent",
			request: dto.GeneralOpenAIRequest{Model: "glm-4-flash"},
			absent:  []string{"response_format"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, err := common.Marshal(requestOpenAI2Zhipu(tt.request))
			require.NoError(t, err)
			var got map[string]any
			require.NoError(t, common.Unmarshal(body, &got))
			for key, want := range tt.want {
				assert.Equal(t, want, got[key])
			}
			for _, key := range tt.absent {
				assert.NotContains(t, got, key)
			}
		})
	}
}
