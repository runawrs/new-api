package ops

import (
	"testing"

	"github.com/QuantumNous/new-api/internal/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBillingPreviewUsesSettlementUnitsAndRequestRules(t *testing.T) {
	in := billingPreview{
		Expression: `(tier("base", p * 2 + c * 10 + cr * 0.5)) * (header("X-Plan") == "a" && param("stream") == true ? 2 : 1)`,
		Semantic: "openai", Input: 1000, Output: 100, Read: 400, GroupRatio: 0.75,
		Headers: map[string]string{"x-plan": "a"}, Body: `{"stream":true}`,
	}
	for _, semantic := range []string{"openai", "anthropic"} {
		in.Semantic = semantic
		if semantic == "anthropic" {
			in.Input = 600
		}
		result, err := in.evaluate()
		require.NoError(t, err)
		assert.Equal(t, 1000.0, result["length"])
		assert.Equal(t, "base", result["tier"])
		assert.Equal(t, common.QuotaRound(0.0036*common.QuotaPerUnit), result["quota"])
		assert.InDelta(t, 0.0036, result["usd"], 0.00000001)
	}
	in.Expression = `tier("base", fixed(0.01) + p * 2 + c * 8)`
	in.Input, in.Read, in.GroupRatio = 1000, 0, 1
	result, err := in.evaluate()
	require.NoError(t, err)
	assert.Equal(t, common.QuotaRound(0.0128*common.QuotaPerUnit), result["quota"])
	in.Expression = "not_valid("
	_, err = in.evaluate()
	require.Error(t, err)
}

func TestBillingPreviewShanghaiPeakAndDaysOff(t *testing.T) {
	in := billingPreview{
		Expression: `deepseekPeak() ? tier("高峰", p * 1.2 + c * 4.8 + cr * 0.024) : tier("谷价", p * 0.6 + c * 2.4 + cr * 0.012)`,
		Semantic: "openai", Input: 10000, Read: 8000, Output: 1000, GroupRatio: 1, Timezone: "Asia/Shanghai",
	}
	for _, tc := range []struct {
		at   string
		peak bool
	}{
		{"2027-01-04T08:59", false}, {"2027-01-04T09:00", true},
		{"2027-01-04T11:59", true}, {"2027-01-04T12:00", false},
		{"2027-01-04T13:59", false}, {"2027-01-04T14:00", true},
		{"2027-01-04T17:59", true}, {"2027-01-04T18:00", false},
		{"2027-01-01T10:00", false}, {"2027-01-09T10:00", false},
		{"2027-01-10T10:00", false}, {"2027-02-10T10:00", false},
		{"2027-02-14T10:00", false}, {"2027-05-08T10:00", false},
		{"2027-10-06T15:00", false}, {"2027-10-08T15:00", true},
	} {
		in.At = tc.at
		result, err := in.evaluate()
		require.NoError(t, err)
		want, tier := 0.003696, "谷价"
		if tc.peak {
			want, tier = 0.007392, "高峰"
		}
		assert.Equal(t, tier, result["tier"], tc.at)
		assert.Equal(t, common.QuotaRound(want*common.QuotaPerUnit), result["quota"], tc.at)
		assert.Equal(t, false, result["calendar_missing"], tc.at)
	}
	in.At = "2099-01-05T10:00"
	result, err := in.evaluate()
	require.NoError(t, err)
	assert.Equal(t, true, result["calendar_missing"])
	assert.Equal(t, "谷价", result["tier"])
}

func TestFlashPreviewAtFiftyThousandQuotaPerUnit(t *testing.T) {
	original := common.QuotaPerUnit
	t.Cleanup(func() { common.QuotaPerUnit = original })
	common.QuotaPerUnit = 50_000
	in := billingPreview{
		Expression: `deepseekPeak() ? tier("高峰", p * 1.2 + c * 4.8 + cr * 0.024) : tier("谷价", p * 0.6 + c * 2.4 + cr * 0.012)`,
		Semantic: "openai", Input: 10000, Read: 8000, Output: 1000, GroupRatio: 1, Timezone: "Asia/Shanghai",
	}
	for _, tc := range []struct {
		at   string
		want int
	}{
		{"2027-01-04T10:00", 370},
		{"2027-01-01T10:00", 185},
		{"2027-01-09T10:00", 185},
	} {
		in.At = tc.at
		result, err := in.evaluate()
		require.NoError(t, err)
		assert.Equal(t, 50_000.0, result["quota_per_unit"])
		assert.Equal(t, tc.want, result["quota"])
		assert.Equal(t, float64(tc.want)/50_000, result["usd"])
	}
}
