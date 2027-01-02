package billing

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/internal/billing/price_expression"
	relaycommon "github.com/QuantumNous/new-api/internal/relay/common"
	usagedomain "github.com/QuantumNous/new-api/internal/usage"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTierLocalInclusivePricing(t *testing.T) {
	expr, err := ContextTiersToExpr(`{"tiers":[{"max_context":1000,"input_price":2},{"max_context":2000,"input_price":2,"cache_price":0},{"max_context":0,"input_price":2,"cache_price":1}]}`)
	require.NoError(t, err)
	for _, tc := range []struct {
		n    int
		want float64
	}{{1000, 2000}, {2000, 3600}, {3000, 5800}} {
		u := &dto.Usage{PromptTokens: tc.n, PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 200}}
		params := BuildTieredTokenParams(u, false, price_expression.UsedVars(expr))
		got, _, err := price_expression.RunExpr(expr, params)
		require.NoError(t, err)
		assert.Equal(t, tc.want, got)
	}
}

func TestAdditiveTierTermsKeepSharedExclusions(t *testing.T) {
	expr := `tier("base", p * 2) + tier("cached", cr * 1)`
	u := &dto.Usage{PromptTokens: 1000, PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 200}}
	params := BuildTieredTokenParams(u, false, price_expression.UsedVars(expr))
	got, _, err := price_expression.RunExpr(expr, params)
	require.NoError(t, err)
	assert.Equal(t, 1800.0, got)
}

func TestTieredWSSPricesAudioAndCacheOnce(t *testing.T) {
	expr := `len <= 100 ? tier("short", p * 2 + c * 4 + cr * 1 + ai * 6 + ao * 8) : tier("long", p * 2 + c * 4)`
	info := &relaycommon.RelayInfo{TieredBillingSnapshot: &price_expression.BillingSnapshot{
		ExprString: expr, ExprHash: price_expression.ExprHashString(expr), GroupRatio: 1,
		BillingMode: BillingModeTieredExpr, QuotaPerUnit: 500000,
	}}
	u := &dto.RealtimeUsage{
		InputTokens: 100, OutputTokens: 50,
		InputTokenDetails:  dto.InputTokenDetails{CachedTokens: 20, AudioTokens: 30},
		OutputTokenDetails: dto.OutputTokenDetails{AudioTokens: 10},
	}
	ok, quota, tr := settleRealtimeUsage(info, u)
	require.True(t, ok)
	require.NotNil(t, tr)
	assert.Equal(t, "short", tr.MatchedTier)
	assert.Equal(t, 270, quota)
	u.InputTokens = 120
	_, quota, tr = settleRealtimeUsage(info, u)
	require.NotNil(t, tr)
	assert.Equal(t, "long", tr.MatchedTier)
	assert.Equal(t, 220, quota)
}

func TestExpressionTimeFrozenAndFallbackVisible(t *testing.T) {
	expr := `((hour("Asia/Shanghai") >= 9 && hour("Asia/Shanghai") < 12) || (hour("Asia/Shanghai") >= 14 && hour("Asia/Shanghai") < 18)) ? tier("高峰(9-12/14-18)", p * 1.2 + c * 4.8 + cr * 0.024) : tier("空闲(其余时段)", p * 0.6 + c * 2.4 + cr * 0.012)`
	at := time.Date(2027, 1, 4, 3, 59, 59, 0, time.UTC)
	info := &relaycommon.RelayInfo{
		BillingRequestInput: &price_expression.RequestInput{At: at.Add(2 * time.Second)},
		TieredBillingSnapshot: &price_expression.BillingSnapshot{
			ExprString: expr, ExprHash: price_expression.ExprHashString(expr), GroupRatio: 1,
			BillingMode: BillingModeTieredExpr, QuotaPerUnit: 500000, PricingTime: at,
		},
	}
	_, quota, tr := TryTieredSettle(info, price_expression.TokenParams{P: 1000})
	require.NotNil(t, tr)
	assert.Equal(t, "高峰(9-12/14-18)", tr.MatchedTier)
	assert.Equal(t, 600, quota)
	info.TieredBillingSnapshot.ExprString = "invalid("
	info.TieredBillingSnapshot.ExprHash = price_expression.ExprHashString("invalid(")
	info.FinalPreConsumedQuota = 123
	_, quota, tr = TryTieredSettle(info, price_expression.TokenParams{})
	assert.Nil(t, tr)
	assert.Equal(t, 123, quota)
	other := map[string]any{}
	usagedomain.InjectTieredBillingInfo(other, info, tr)
	assert.Equal(t, "preconsume", other["billing_fallback"])
	assert.Equal(t, at.Unix(), other["pricing_time"])
}
