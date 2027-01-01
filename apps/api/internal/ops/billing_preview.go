package ops

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/internal/billing"
	"github.com/QuantumNous/new-api/internal/billing/price_expression"
	"github.com/QuantumNous/new-api/internal/common"
	"github.com/QuantumNous/new-api/internal/transport/contract"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

type billingPreview struct {
	Expression string            `json:"expression"`
	GroupRatio float64           `json:"group_ratio"`
	At         string            `json:"at"`
	Timezone   string            `json:"timezone"`
	Semantic   string            `json:"semantic"`
	Headers    map[string]string `json:"headers"`
	Body       string            `json:"body"`
	Input      int               `json:"input"`
	Output     int               `json:"output"`
	Read       int               `json:"cr"`
	Write      int               `json:"cc"`
	WriteHour  int               `json:"cc1h"`
	Image      int               `json:"img"`
	ImageOut   int               `json:"img_o"`
	Audio      int               `json:"ai"`
	AudioOut   int               `json:"ao"`
}

// PreviewBillingExpression runs settlement on synthetic usage only. No relay,
// wallet, subscription or live request headers participate in a preview.
func PreviewBillingExpression(c contract.Context) {
	input := billingPreview{GroupRatio: 1, Semantic: "openai", Timezone: "Asia/Shanghai"}
	if err := c.BindJSON(&input); err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := input.evaluate()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, result)
}

func (in billingPreview) evaluate() (common.H, error) {
	if in.Semantic != "openai" && in.Semantic != "anthropic" {
		return nil, fmt.Errorf("unknown usage format")
	}
	if in.GroupRatio < 0 || math.IsNaN(in.GroupRatio) || math.IsInf(in.GroupRatio, 0) {
		return nil, fmt.Errorf("invalid group ratio")
	}
	for _, n := range []int{in.Input, in.Output, in.Read, in.Write, in.WriteHour, in.Image, in.ImageOut, in.Audio, in.AudioOut} {
		if n < 0 || n > math.MaxInt32 {
			return nil, fmt.Errorf("token count outside supported range")
		}
	}
	if in.Semantic == "openai" && in.WriteHour != 0 {
		return nil, fmt.Errorf("select Anthropic for one-hour cache writes")
	}
	if strings.TrimSpace(in.Body) != "" {
		var body any
		if err := common.UnmarshalJsonStr(in.Body, &body); err != nil {
			return nil, err
		}
	}
	loc, err := time.LoadLocation(in.Timezone)
	if err != nil {
		return nil, err
	}
	at := time.Now().In(loc)
	if in.At != "" {
		at, err = time.ParseInLocation("2006-01-02T15:04", in.At, loc)
		if err != nil {
			return nil, err
		}
	}
	if _, err := price_expression.CompileFromCache(in.Expression); err != nil {
		return nil, err
	}
	usage := &dto.Usage{
		PromptTokens:     in.Input,
		CompletionTokens: in.Output,
		UsageSemantic:    in.Semantic,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens: in.Read, CachedCreationTokens: in.Write,
			ImageTokens: in.Image, AudioTokens: in.Audio,
		},
		CompletionTokenDetails: dto.OutputTokenDetails{ImageTokens: in.ImageOut, AudioTokens: in.AudioOut},
		ClaudeCacheCreation5mTokens: in.Write,
		ClaudeCacheCreation1hTokens: in.WriteHour,
	}
	params := billing.BuildTieredTokenParams(usage, in.Semantic == "anthropic", price_expression.UsedVars(in.Expression))
	snap := &price_expression.BillingSnapshot{
		PricingTime: at, ExprString: in.Expression, ExprHash: price_expression.ExprHashString(in.Expression),
		ExprVersion: price_expression.ExprVersion(in.Expression), GroupRatio: in.GroupRatio, QuotaPerUnit: common.QuotaPerUnit,
	}
	if snap.QuotaPerUnit <= 0 || math.IsNaN(snap.QuotaPerUnit) || math.IsInf(snap.QuotaPerUnit, 0) {
		return nil, fmt.Errorf("invalid QuotaPerUnit")
	}
	result, err := price_expression.ComputeTieredQuotaWithRequest(snap, params, price_expression.RequestInput{
		Headers: in.Headers, Body: []byte(in.Body),
	})
	if err != nil {
		return nil, err
	}
	if result.Clamp != nil || result.ActualQuotaBeforeGroup < 0 {
		return nil, fmt.Errorf("invalid or out-of-range price")
	}
	return common.H{
		"tier": result.MatchedTier, "quota": result.ActualQuotaAfterGroup,
		"usd":            float64(result.ActualQuotaAfterGroup) / snap.QuotaPerUnit,
		"quota_per_unit": snap.QuotaPerUnit,
		"rules": result.RequestRules, "calendar_missing": result.CalendarMissing,
		"at": at.Format(time.RFC3339), "length": params.Len,
	}, nil
}
