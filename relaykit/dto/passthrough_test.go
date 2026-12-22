package dto

import (
	"strings"
	"testing"
)

func TestValidateSystemOneBodyAcceptsContractSample(t *testing.T) {
	body := []byte(`{
		"model": "Gcable-Decision",
		"state": "9月的账单被扣了两次款。",
		"questions": {
			"refund": {"type": "noul", "instructions": "客户是否在要求退款？"},
			"queue": {"type": "choice", "instructions": "交给哪个团队？",
				"criteria": {"billing": "账单退款", "technical": "接口故障"}},
			"anger": {"type": "score", "instructions": "有多不满？",
				"criteria": ["平静", "略有不满", "明显不满", "愤怒"]}
		}
	}`)
	if err := ValidateSystemOneBody(body); err != nil {
		t.Fatalf("expected valid body, got %v", err)
	}
}

func TestValidateSystemOneBodyAcceptsStructuredState(t *testing.T) {
	for _, state := range []string{`{"ticket": 1}`, `["a", "b"]`, `""`} {
		body := []byte(`{"model":"Gcable-Decision","state":` + state +
			`,"questions":{"q":{"type":"noul","instructions":"x"}}}`)
		if err := ValidateSystemOneBody(body); err != nil {
			t.Fatalf("state %s should be accepted, got %v", state, err)
		}
	}
}

func TestValidateSystemOneBodyRejects(t *testing.T) {
	cases := []struct {
		name        string
		body        string
		wantStatus  int
		wantMessage string
	}{
		{
			name:        "openai messages field",
			body:        `{"model":"Gcable-Decision","state":"hi","messages":[{"role":"user","content":"x"}],"questions":{"q":{"type":"noul","instructions":"x"}}}`,
			wantStatus:  400,
			wantMessage: "unknown request fields: ['messages']",
		},
		{
			name:        "sampling params and stream",
			body:        `{"model":"Gcable-Decision","state":"hi","stream":true,"temperature":0.2,"questions":{"q":{"type":"noul","instructions":"x"}}}`,
			wantStatus:  400,
			wantMessage: "unknown request fields: ['stream', 'temperature']",
		},
		{
			name:        "missing model",
			body:        `{"state":"hi","questions":{"q":{"type":"noul","instructions":"x"}}}`,
			wantStatus:  400,
			wantMessage: "model must be a non-empty string",
		},
		{
			name:        "numeric state",
			body:        `{"model":"Gcable-Decision","state":42,"questions":{"q":{"type":"noul","instructions":"x"}}}`,
			wantStatus:  400,
			wantMessage: "state must be text, an object, or an array",
		},
		{
			name:        "empty questions",
			body:        `{"model":"Gcable-Decision","state":"hi","questions":{}}`,
			wantStatus:  400,
			wantMessage: "questions must be a nonempty mapping",
		},
		{
			name:        "bogus question type",
			body:        `{"model":"Gcable-Decision","state":"hi","questions":{"q":{"type":"boolean","instructions":"x"}}}`,
			wantStatus:  422,
			wantMessage: "type must be one of",
		},
		{
			name:        "choice criteria as array",
			body:        `{"model":"Gcable-Decision","state":"hi","questions":{"q":{"type":"choice","instructions":"x","criteria":["a","b"]}}}`,
			wantStatus:  422,
			wantMessage: "criteria must name 2 to 255 options",
		},
		{
			name:        "choice with single option",
			body:        `{"model":"Gcable-Decision","state":"hi","questions":{"q":{"type":"choice","instructions":"x","criteria":{"a":"A"}}}}`,
			wantStatus:  422,
			wantMessage: "criteria must name 2 to 255 options",
		},
		{
			name:        "score with eleven levels",
			body:        `{"model":"Gcable-Decision","state":"hi","questions":{"q":{"type":"score","instructions":"x","criteria":["1","2","3","4","5","6","7","8","9","10","11"]}}}`,
			wantStatus:  422,
			wantMessage: "criteria must list 2 to 10 levels",
		},
		{
			name:        "noul without instructions",
			body:        `{"model":"Gcable-Decision","state":"hi","questions":{"q":{"type":"noul"}}}`,
			wantStatus:  422,
			wantMessage: "a noul question needs instructions",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateSystemOneBody([]byte(tc.body))
			if err == nil {
				t.Fatalf("expected rejection, got nil")
			}
			fieldErr, ok := err.(*SystemOneFieldError)
			if !ok {
				t.Fatalf("expected *SystemOneFieldError, got %T", err)
			}
			if fieldErr.Status != tc.wantStatus {
				t.Fatalf("status = %d, want %d (%s)", fieldErr.Status, tc.wantStatus, fieldErr.Message)
			}
			if !strings.Contains(fieldErr.Message, tc.wantMessage) {
				t.Fatalf("message = %q, want substring %q", fieldErr.Message, tc.wantMessage)
			}
		})
	}
}

func TestValidateSystemOneBodyRejectsNonObject(t *testing.T) {
	if err := ValidateSystemOneBody([]byte(`[]`)); err == nil {
		t.Fatal("expected rejection for array body")
	}
	if err := ValidateSystemOneBody([]byte(`not json`)); err == nil {
		t.Fatal("expected rejection for non-JSON body")
	}
}
