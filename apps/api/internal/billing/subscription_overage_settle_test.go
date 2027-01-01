package billing

import (
	"math"
	"testing"

	"github.com/QuantumNous/new-api/internal/billing/settlecore"
	"github.com/QuantumNous/new-api/internal/common/dbx"
	relaycommon "github.com/QuantumNous/new-api/internal/relay/common"
	"github.com/QuantumNous/new-api/internal/transport/fiberadapter"
	"github.com/stretchr/testify/require"
)

// TestSubscriptionSettleChargesOverageAsWalletDebt pins the F8 invariant:
// a post-delivery settlement delta larger than the subscription's remaining
// quota must consume the subscription to its cap AND charge the remainder to
// the wallet (debt-allowed, mirroring WalletFunding.Settle). Before the fix
// the strict all-or-nothing delta failed, the settle error was logged away,
// and the delivered overage was billed to nobody.
func TestSubscriptionSettleChargesOverageAsWalletDebt(t *testing.T) {
	setupIdentityTestDB(t)
	seedUser(t, 91, 700)
	require.NoError(t, dbx.DB.Create(&UserSubscription{
		Id: 93, UserId: 91, AmountTotal: 1000, AmountUsed: 900, Status: "active",
	}).Error)

	funding := &SubscriptionFunding{userId: 91, subscriptionId: 93}
	require.NoError(t, funding.Settle(200))

	var used int64
	require.NoError(t, dbx.DB.Raw("SELECT amount_used FROM user_subscriptions WHERE id = ?", 93).Scan(&used).Error)
	require.Equal(t, int64(1000), used, "subscription absorbs everything up to its cap")
	require.Equal(t, int64(100), funding.WalletOverflow, "overflow portion recorded on funding")
	require.Equal(t, 700-100, scanUserQuota(t), "the 100-unit overflow is charged to the wallet")
}

// TestSubscriptionSettleOverflowSplitsPostDeltaAndWalletOverflow pins the
// split-charge invariant: when a delivery settle exceeds the subscription's
// remaining quota, SubscriptionPostDelta must only contain the portion the
// subscription absorbed, and the wallet overflow must be recorded separately
// on both the funding source and the relay info for accurate log attribution.
func TestSubscriptionSettleOverflowSplitsPostDeltaAndWalletOverflow(t *testing.T) {
	setupIdentityTestDB(t)
	seedUser(t, 91, 700)
	require.NoError(t, dbx.DB.Create(&UserSubscription{
		Id: 93, UserId: 91, AmountTotal: 1000, AmountUsed: 900, Status: "active",
	}).Error)

	relayInfo := &relaycommon.RelayInfo{
		UserId:       91,
		IsPlayground: true, // skip token quota adjustment
	}
	funding := &SubscriptionFunding{userId: 91, subscriptionId: 93}
	session := &BillingSession{
		relayInfo:        relayInfo,
		funding:          funding,
		preConsumedQuota: 0,
	}

	// delta = 200, subscription remaining = 100 → overflow = 100
	require.NoError(t, session.Settle(200))

	require.Equal(t, int64(100), funding.WalletOverflow, "overflow portion recorded on funding")
	require.Equal(t, int64(100), relayInfo.SubscriptionPostDelta, "post delta counts only the subscription-absorbed portion")
	require.Equal(t, int64(100), relayInfo.SubscriptionWalletOverflow, "wallet overflow recorded on relay info")
}

// TestSubscriptionSettleWithinRemainingQuotaLeavesWalletUntouched guards the
// happy path of the capped settle: no cap hit, wallet untouched.
func TestSubscriptionSettleWithinRemainingQuotaLeavesWalletUntouched(t *testing.T) {
	setupIdentityTestDB(t)
	seedUser(t, 91, 700)
	require.NoError(t, dbx.DB.Create(&UserSubscription{
		Id: 93, UserId: 91, AmountTotal: 1000, AmountUsed: 100, Status: "active",
	}).Error)

	funding := &SubscriptionFunding{userId: 91, subscriptionId: 93}
	require.NoError(t, funding.Settle(200))

	var used int64
	require.NoError(t, dbx.DB.Raw("SELECT amount_used FROM user_subscriptions WHERE id = ?", 93).Scan(&used).Error)
	require.Equal(t, int64(300), used)
	require.Equal(t, 700, scanUserQuota(t))
}

// TestSubscriptionSettleNegativeDeltaRefunds keeps the refund leg on the
// strict delta path (floor at zero), so settle adjustments can still give
// quota back without touching the wallet.
func TestSubscriptionSettleNegativeDeltaRefunds(t *testing.T) {
	setupIdentityTestDB(t)
	seedUser(t, 91, 700)
	require.NoError(t, dbx.DB.Create(&UserSubscription{
		Id: 93, UserId: 91, AmountTotal: 1000, AmountUsed: 300, Status: "active",
	}).Error)

	funding := &SubscriptionFunding{userId: 91, subscriptionId: 93}
	require.NoError(t, funding.Settle(-500))

	var used int64
	require.NoError(t, dbx.DB.Raw("SELECT amount_used FROM user_subscriptions WHERE id = ?", 93).Scan(&used).Error)
	require.Equal(t, int64(0), used)
	require.Equal(t, 700, scanUserQuota(t))
}

func TestSubscriptionStrictMeteringAndFinalSettlement(t *testing.T) {
	setupIdentityTestDB(t)
	seedUser(t, 91, 700)
	plan := seedSubscriptionKindPlan(t, 9310, SubscriptionKindTime, nil, nil, 100)
	first := activeSubscriptionForKindTest(t, 91, plan)
	second := activeSubscriptionForKindTest(t, 91, plan)
	res, err := PreConsumeUserSubscription("first", 91, "default", "gpt-4o", 0, 90)
	require.NoError(t, err)
	require.Equal(t, first.Id, res.UserSubscriptionId)
	info := &relaycommon.RelayInfo{
		UserId: 91, IsPlayground: true, BillingSource: settlecore.BillingSourceSubscription,
		SubscriptionId: first.Id, FinalPreConsumedQuota: 90,
	}
	require.Error(t, PostConsumeQuota(info, 20, 0, false))
	require.NoError(t, dbx.DB.First(first, first.Id).Error)
	require.Equal(t, int64(90), first.AmountUsed)
	ctx, _ := fiberadapter.NewSyntheticContext(nil)
	require.NoError(t, SettleBilling(ctx, info, 110))
	require.Equal(t, int64(10), info.SubscriptionPostDelta)
	require.Equal(t, int64(10), info.SubscriptionWalletOverflow)
	require.Equal(t, 690, scanUserQuota(t))
	res, err = PreConsumeUserSubscription("next", 91, "default", "gpt-4o", 0, 1)
	require.NoError(t, err)
	require.Equal(t, second.Id, res.UserSubscriptionId)
}

func TestUnlimitedSubscriptionDoesNotWrap(t *testing.T) {
	setupIdentityTestDB(t)
	sub := seedActiveUserSubscription(t, &UserSubscription{UserId: 91, AmountUsed: math.MaxInt64 - 2})
	require.Error(t, PostConsumeUserSubscriptionDelta(sub.Id, 3))
	overflow, err := PostConsumeUserSubscriptionDeltaCapped(sub.Id, 5)
	require.NoError(t, err)
	require.Equal(t, int64(3), overflow)
	require.NoError(t, dbx.DB.First(sub, sub.Id).Error)
	require.Equal(t, int64(math.MaxInt64), sub.AmountUsed)
}
