package annualrecap

import (
	"context"

	"github.com/QuantumNous/new-api/internal/common"
)

const previewUserID = 3

func earlyAccess(id int, now int64) bool {
	if id != previewUserID || now < start || now >= launch || !live() {
		return false
	}
	end := common.GetEnvOrDefault("ANNUAL_RECAP_CLOSE_AT", 0)
	return end == 0 || now < int64(end)
}

// Read just the preview account on demand. Never initialize the real campaign,
// persist a preview draw, or relax the guards on Seen and Claim.
func previewReport(ctx context.Context, now int64) (common.H, error) {
	r, err := newCampaign().rates()
	if err != nil {
		return nil, err
	}
	batch, err := collect(ctx, []int{previewUserID}, min(now+1, cutoff), r)
	if err != nil {
		return nil, err
	}
	row, err := batch[previewUserID].snapshot(previewUserID, r, 0)
	if err != nil {
		return nil, err
	}
	if row.Hold != "" || row.Reward == 0 {
		// No publishable report yet. Never show another account's statistics.
		return common.H{
			"preview": true, "sample": true, "claimed": false, "year": "2026",
			"daysUsed": 30, "totalRecharged": "50.00", "totalSpent": "30.00",
			"peakDate": "12 月 20 日", "peakTokens": "86300", "peakDaySpent": "5.70",
			"latestTimeBefore8am": "02:16", "longestStreakText": "2 小时 56 分",
			"favoriteModelName": "DeepSeek", "favoriteModelKey": "deepseek", "amount": "3.88",
		}, nil
	}
	var data common.H
	if err := common.UnmarshalJsonStr(row.Payload, &data); err != nil {
		return nil, err
	}
	data["preview"], data["claimed"] = true, false
	return data, nil
}
