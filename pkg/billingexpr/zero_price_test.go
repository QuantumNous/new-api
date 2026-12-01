package billingexpr

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPricesAtZero(t *testing.T) {
	tests := []struct {
		name string
		expr string
		want bool
	}{
		{name: "zero expression", expr: `tier("base", p * 0 + c * 0)`, want: true},
		{name: "constant zero", expr: `tier("base", 0)`, want: true},
		{name: "fixed zero", expr: `tier("base", fixed(0))`, want: true},
		{name: "paid input and output", expr: `tier("base", p * 1.5 + c * 7.5)`, want: false},
		{name: "completion only", expr: `tier("base", c * 2)`, want: false},
		{name: "cache read only", expr: `tier("base", cr * 0.1)`, want: false},
		{name: "cache write only", expr: `tier("base", cc * 2)`, want: false},
		{name: "image only", expr: `tier("base", img * 5)`, want: false},
		{name: "audio only", expr: `tier("base", ai * 3)`, want: false},
		{name: "fixed non-zero", expr: `tier("base", fixed(0.5))`, want: false},
		{name: "context tier charges above the boundary", expr: `len >= 256000 ? tier("long", p * 6) : tier("short", p * 0)`, want: false},
		{name: "context tier charges below the boundary", expr: `len < 256000 ? tier("short", p * 6) : tier("long", p * 0)`, want: false},
		{name: "joint minimum", expr: `min(p, c)`, want: false},
		{name: "zero expression with time multiplier", expr: `tier("base", p * 0 + c * 0) * (hour("Asia/Shanghai") >= 14 ? 2 : 1)`, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, PricesAtZero(tt.expr, ExprHashString(tt.expr), RequestInput{}))
		})
	}
}

// PricesAtZero must not be fooled by an expression that only cancels when
// several dimensions share one magnitude.
func TestPricesAtZeroIndependentDimensions(t *testing.T) {
	const expr = `tier("base", max(p-cr, 0) + max(c-cc, 0))`
	assert.False(t, PricesAtZero(expr, ExprHashString(expr), RequestInput{}))
}
