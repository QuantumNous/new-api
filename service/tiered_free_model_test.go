package service

import (
	"testing"

	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A free tiered_expr model (an expression that prices at zero, e.g.
// `p * 0 + c * 0`) must not open a BillingSession when the selected group is
// paid. Opening one would gate the request on the user's wallet balance and
// reject free traffic from users who are already in arrears.
func TestPrepareTieredBillingForSelectedGroupZeroPricedExpressionStaysFree(t *testing.T) {
	const expr = `tier("base", p * 0 + c * 0)`
	relayInfo := &relaycommon.RelayInfo{
		TieredBillingSnapshot: &billingexpr.BillingSnapshot{
			BillingMode:               "tiered_expr",
			ExprString:                expr,
			ExprHash:                  billingexpr.ExprHashString(expr),
			GroupRatio:                0.20,
			EstimatedQuotaBeforeGroup: 0,
			EstimatedQuotaAfterGroup:  0,
			QuotaPerUnit:              testQuotaPerUnit,
		},
		PriceData: types.PriceData{
			FreeModel:      true,
			GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 0.20},
		},
	}

	require.Nil(t, PrepareTieredBillingForSelectedGroup(nil, relayInfo))

	// No session was created, so nothing can reject an unpaid balance later.
	assert.Nil(t, relayInfo.Billing)
	assert.True(t, relayInfo.PriceData.FreeModel, "a zero-priced expression must stay free")
	assert.Equal(t, 0, relayInfo.FinalPreConsumedQuota)
}
