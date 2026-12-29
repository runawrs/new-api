package annualrecap

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/internal/billing"
	"github.com/QuantumNous/new-api/internal/common"
	"github.com/QuantumNous/new-api/internal/common/dbx"
	"github.com/QuantumNous/new-api/internal/identity"
	"github.com/QuantumNous/new-api/internal/task"
	"github.com/QuantumNous/new-api/internal/usage"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func database(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sql, err := db.DB()
	require.NoError(t, err)
	sql.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sql.Close() })
	return db
}

func fixture(t *testing.T) *gorm.DB {
	t.Helper()
	t.Setenv("ANNUAL_RECAP_MODE", "")
	t.Setenv("ANNUAL_RECAP_CLOSE_AT", "0")
	t.Setenv("ANNUAL_RECAP_LAG_SECONDS", "30")
	db := database(t)
	old, logDB, unit, rate := dbx.DB, dbx.LogDB, common.QuotaPerUnit, billing.USDExchangeRate
	dbx.DB, dbx.LogDB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	dbx.InitColumns()
	common.LogConsumeEnabled = true
	common.RedisEnabled = false
	common.QuotaPerUnit, billing.USDExchangeRate = 10000, 1
	t.Cleanup(func() { dbx.DB, dbx.LogDB, common.QuotaPerUnit, billing.USDExchangeRate = old, logDB, unit, rate })
	require.NoError(t, db.AutoMigrate(&identity.User{}, &usage.Log{}, &billing.TopUp{}, &billing.SubscriptionOrder{}, &task.Task{}, &task.Midjourney{}, &Campaign{}, &Snapshot{}, &Receipt{}))
	require.NoError(t, db.Create(&identity.User{Id: 7, Username: "recap", Status: 1, Quota: 120, UsedQuota: 987}).Error)
	return db
}

func at(seconds int64) func() time.Time {
	return func() time.Time { return time.Unix(seconds, 0) }
}

func TestAutomaticSchedule(t *testing.T) {
	db := fixture(t)
	ctx := t.Context()
	require.Equal(t, time.Date(2026, 12, 31, 8, 0, 0, 0, shanghai).Unix(), cutoff)
	require.Equal(t, time.Date(2026, 12, 31, 8, 5, 0, 0, shanghai).Unix(), launch)
	old := clock
	t.Cleanup(func() { clock = old })
	clock = at(cutoff - preWake - 1)
	assert.False(t, ShouldRun())
	_, err := Run(ctx)
	require.NoError(t, err)
	clock = at(cutoff - preWake)
	assert.True(t, ShouldRun())
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = Run(canceled)
	require.ErrorIs(t, err, context.Canceled)
	require.NoError(t, prepare(ctx, at(cutoff-1)))
	var count int64
	require.NoError(t, db.Model(&Campaign{}).Count(&count).Error)
	assert.Zero(t, count)
	require.NoError(t, db.Create(&usage.Log{UserId: 7, Type: 2, CreatedAt: cutoff - 1, Quota: 10000}).Error)
	clock = at(cutoff)
	assert.True(t, ShouldRun())
	_, err = Run(ctx)
	require.NoError(t, err)
	var first Snapshot
	require.NoError(t, db.Where("user_id = ?", 7).Take(&first).Error)
	assert.EqualValues(t, 100, first.Spend)
	assert.Positive(t, first.Reward)
	// An already eligible account can change tiers on a delayed pre-cutoff settlement.
	require.NoError(t, db.Create(&usage.Log{UserId: 7, Type: 2, CreatedAt: cutoff - 1, Quota: 300000}).Error)
	clock = at(cutoff + 30)
	assert.True(t, ShouldRun())
	_, err = Run(ctx)
	require.NoError(t, err)
	assert.False(t, ShouldRun())
	_, err = claim(ctx, 7, launch-1)
	assert.ErrorIs(t, err, unavailable)
	require.NoError(t, db.Model(&Receipt{}).Count(&count).Error)
	assert.Zero(t, count)
	row, err := ready(db, 7, launch)
	require.NoError(t, err)
	assert.EqualValues(t, 3100, row.Spend)
	assert.GreaterOrEqual(t, row.Reward, 300)
	clock = at(launch)
	t.Setenv("ANNUAL_RECAP_MODE", "off")
	assert.False(t, ShouldRun())
	_, err = ready(db, 7, launch)
	assert.ErrorIs(t, err, unavailable)
}

func TestResumeAfterLaunch(t *testing.T) {
	db := fixture(t)
	ctx := t.Context()
	old := clock
	t.Cleanup(func() { clock = old })
	clock = at(launch)
	require.NoError(t, db.Create(&[]usage.Log{
		{UserId: 7, Type: 2, CreatedAt: start + 1, Quota: 10000},
		{UserId: 8, Type: 2, CreatedAt: start + 1, Quota: 300000},
	}).Error)
	// Simulate a restart after one successful batch.
	c, err := campaign(db)
	require.NoError(t, err)
	require.NoError(t, enqueue(ctx, db, c, false, 30))
	c.Final = true
	require.NoError(t, enqueue(ctx, db, c, true, 30))
	c.Rechecked = true
	require.NoError(t, recalculate(ctx, db, c, []int{7}, cutoff))
	before, err := ready(db, 7, launch)
	require.NoError(t, err)
	_, err = ready(db, 8, launch)
	assert.ErrorIs(t, err, errPending)
	_, err = claim(ctx, 8, launch)
	assert.ErrorIs(t, err, errPending)
	assert.True(t, ShouldRun())
	_, err = Run(ctx)
	require.NoError(t, err)
	after, err := ready(db, 7, launch+1)
	require.NoError(t, err)
	assert.Equal(t, before, after)
	_, err = ready(db, 8, launch+1)
	require.NoError(t, err)
	assert.False(t, ShouldRun())
}

func TestFenThresholds(t *testing.T) {
	for _, tc := range [][3]int{{97, 0, 0}, {98, 10, 20}, {100, 10, 20}, {997, 10, 20}, {998, 50, 120}, {1000, 50, 120}, {2997, 50, 120}, {2998, 300, 500}, {3000, 300, 500}} {
		lo, hi := band(int64(tc[0]))
		assert.Equal(t, tc[1], lo)
		assert.Equal(t, tc[2], hi)
	}
	r, err := (Campaign{Unit: "500000", Rate: "1"}).rates()
	require.NoError(t, err)
	for _, fen := range []int{10, 20, 50, 120, 300, 500} {
		q, err := r.quota(fen)
		require.NoError(t, err)
		f, err := r.fen(int64(q))
		require.NoError(t, err)
		assert.Equal(t, int64(fen), f)
	}
}

func TestRecapUsesWalletUnitsAtParity(t *testing.T) {
	for _, tc := range []struct {
		name string
		unit int
	}{
		{"50k", 50_000},
		{"500k", 500_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := fixture(t)
			common.QuotaPerUnit, billing.USDExchangeRate = float64(tc.unit), 7.3
			require.NoError(t, db.Create(&billing.TopUp{UserId: 7, Amount: 50, TradeNo: "parity", Status: common.TopUpStatusSuccess, CompleteTime: start + 10}).Error)
			require.NoError(t, db.Create(&[]usage.Log{
				{UserId: 7, Type: 2, CreatedAt: start + 1, Quota: 30 * tc.unit},
				{UserId: 8, Type: 2, CreatedAt: start + 1, Quota: 97 * tc.unit / 100},
				{UserId: 9, Type: 2, CreatedAt: start + 1, Quota: tc.unit},
			}).Error)
			require.NoError(t, prepare(t.Context(), at(launch)))
			c, err := campaign(db)
			require.NoError(t, err)
			require.Equal(t, "1", c.Rate)
			r, err := c.rates()
			require.NoError(t, err)
			q, err := r.quota(388)
			require.NoError(t, err)
			assert.Equal(t, 388*tc.unit/100, q)

			_, err = ready(db, 8, launch)
			require.ErrorIs(t, err, unavailable)
			low, err := ready(db, 9, launch)
			require.NoError(t, err)
			assert.EqualValues(t, 100, low.Spend)
			assert.LessOrEqual(t, low.Reward, 20)

			billing.USDExchangeRate = 6.8
			row, err := ready(db, 7, launch)
			require.NoError(t, err)
			assert.EqualValues(t, 3000, row.Spend)
			assert.Contains(t, row.Payload, `"totalSpent":"30.00"`)
			assert.Contains(t, row.Payload, `"peakDaySpent":"30.00"`)
			assert.Contains(t, row.Payload, `"totalRecharged":"50.00"`)
			assert.GreaterOrEqual(t, row.Reward, 300)
			for range 2 {
				receipt, err := claim(t.Context(), 7, launch)
				require.NoError(t, err)
				assert.Equal(t, row.Reward*tc.unit/100, receipt.Credit)
			}
			var u identity.User
			require.NoError(t, db.First(&u, 7).Error)
			assert.Equal(t, 120+row.Reward*tc.unit/100, u.Quota)
		})
	}
}

func TestRejectIncompatibleCampaignRate(t *testing.T) {
	_, err := (Campaign{Unit: "500000", Rate: "7.3"}).rates()
	require.Error(t, err)
}

func TestCutoffNetUsageAndReport(t *testing.T) {
	db := fixture(t)
	ctx := context.Background()
	require.NoError(t, db.Create(&billing.TopUp{UserId: 8, Amount: 50, TradeNo: "top", Status: common.TopUpStatusSuccess, CompleteTime: start + 10}).Error)
	require.NoError(t, db.Create(&[]usage.Log{
		{UserId: 7, Type: 2, Quota: 500000, CreatedAt: start - 1},
		{UserId: 7, Type: 2, Quota: 80000, CreatedAt: start, ModelName: "claude", Other: `{"billing_source":"subscription","subscription_consumed":60000,"wallet_quota_deducted":20000}`},
		{UserId: 7, Type: 2, Quota: 30000, CreatedAt: start + 420, ModelName: "claude", PromptTokens: 88},
		{UserId: 7, Type: 6, Quota: 10500, CreatedAt: start + 500},
		{UserId: 7, Type: 2, Quota: 999999, CreatedAt: cutoff},
		{UserId: 9, Type: 2, Quota: 9799, CreatedAt: cutoff - 1},
		{UserId: 10, Type: 2, Quota: 49, CreatedAt: start + 1},
		{UserId: 10, Type: 2, Quota: 9701, CreatedAt: start + 2},
	}).Error)
	require.NoError(t, prepare(ctx, at(cutoff-600)))
	_, err := ready(db, 7, cutoff-1)
	require.Error(t, err)
	require.NoError(t, prepare(ctx, at(cutoff)))
	_, err = ready(db, 7, launch-1)
	require.ErrorIs(t, err, unavailable)
	require.NoError(t, db.Create(&usage.Log{UserId: 11, Type: 2, Quota: 300000, CreatedAt: cutoff - 1}).Error)
	require.NoError(t, prepare(ctx, at(cutoff+31)))
	row, err := ready(db, 7, launch)
	require.NoError(t, err)
	assert.EqualValues(t, 995, row.Spend)
	assert.Contains(t, row.Payload, "7 分")
	assert.Contains(t, row.Payload, "claude")
	_, err = ready(db, 8, launch)
	assert.ErrorIs(t, err, unavailable)
	first, err := ready(db, 11, launch)
	require.NoError(t, err)
	assert.EqualValues(t, 3000, first.Spend)
	late, err := ready(db, 9, launch)
	require.NoError(t, err)
	assert.EqualValues(t, 98, late.Spend)
	rounded, err := ready(db, 10, launch)
	require.NoError(t, err)
	assert.EqualValues(t, 98, rounded.Spend)
	require.NoError(t, prepare(ctx, at(cutoff+600)))
	frozen, err := ready(db, 7, cutoff+600)
	require.NoError(t, err)
	assert.Equal(t, row, frozen)
	t.Setenv("ANNUAL_RECAP_MODE", "preview")
	_, err = claim(ctx, 7, cutoff+600)
	assert.ErrorIs(t, err, unavailable)
}

func TestTaskFinalChargeOnly(t *testing.T) {
	db := fixture(t)
	require.NoError(t, db.Create(&task.Task{UserId: 7, TaskID: "video", Status: task.TaskStatusSuccess, Quota: 90000, SubmitTime: start + 1, FinishTime: start + 120}).Error)
	require.NoError(t, db.Create(&task.Task{UserId: 7, TaskID: "queued", Status: task.TaskStatusQueued, Quota: 500000, SubmitTime: start + 1}).Error)
	require.NoError(t, db.Create(&[]usage.Log{
		{UserId: 7, Type: 2, Quota: 120000, CreatedAt: start + 1, Other: `{"is_task":true}`},
		{UserId: 7, Type: 2, Quota: 500000, CreatedAt: start + 1, Other: `{"is_task":true}`},
		{UserId: 7, Type: 6, Quota: 30000, CreatedAt: start + 120, Other: `{"task_id":"video"}`},
	}).Error)
	require.NoError(t, prepare(context.Background(), at(cutoff+90)))
	row, err := ready(db, 7, launch)
	require.NoError(t, err)
	assert.EqualValues(t, 900, row.Spend)
}

func eligible(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.Create(&Campaign{Year: year, Unit: "10000", Rate: "1", Final: true, Rechecked: true}).Error)
	require.NoError(t, db.Create(&Snapshot{Year: year, UserID: 7, Spend: 1000, Reward: 100, Credit: 10000}).Error)
}

func TestConcurrentClaimAndRetry(t *testing.T) {
	db := fixture(t)
	eligible(t, db)
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			receipt, err := claim(context.Background(), 7, launch)
			assert.NoError(t, err)
			assert.Equal(t, "AR26-7", receipt.Serial)
		})
	}
	wg.Wait()
	var u identity.User
	require.NoError(t, db.First(&u, 7).Error)
	assert.Equal(t, 10120, u.Quota)
	assert.EqualValues(t, 987, u.UsedQuota)
	var receipts []Receipt
	require.NoError(t, db.Find(&receipts).Error)
	require.Len(t, receipts, 1)
	var logs []usage.Log
	require.NoError(t, db.Find(&logs).Error)
	require.Len(t, logs, 1)
	assert.Equal(t, usage.LogTypeSystem, logs[0].Type)
	assert.Contains(t, logs[0].Content, "¥1.00")
	_, err := claim(context.Background(), 8, launch)
	assert.ErrorIs(t, err, unavailable)
}

func TestOverflowAndLogFailureRollBack(t *testing.T) {
	db := fixture(t)
	eligible(t, db)
	require.NoError(t, db.Model(&identity.User{}).Where("id=7").Update("quota", common.MaxQuota-10).Error)
	_, err := claim(context.Background(), 7, launch)
	assert.ErrorIs(t, err, capacity)
	require.NoError(t, db.Model(&identity.User{}).Where("id=7").Update("quota", 120).Error)
	require.NoError(t, db.Migrator().DropTable(&usage.Log{}))
	_, err = claim(context.Background(), 7, launch)
	require.Error(t, err)
	var count int64
	require.NoError(t, db.Model(&Receipt{}).Count(&count).Error)
	assert.Zero(t, count)
	var u identity.User
	require.NoError(t, db.First(&u, 7).Error)
	assert.Equal(t, 120, u.Quota)
}

func TestSplitLogRecovery(t *testing.T) {
	db := fixture(t)
	eligible(t, db)
	dbx.LogDB = database(t)
	ctx := context.Background()
	_, err := claim(ctx, 7, launch)
	require.NoError(t, err)
	require.NoError(t, dbx.LogDB.AutoMigrate(&usage.Log{}))
	require.NoError(t, deliverPending(ctx, launch+150))
	require.NoError(t, deliverPending(ctx, launch+300))
	_, err = claim(ctx, 7, launch+500)
	require.NoError(t, err)
	var count int64
	require.NoError(t, dbx.LogDB.Model(&usage.Log{}).Count(&count).Error)
	assert.EqualValues(t, 1, count)
	var u identity.User
	require.NoError(t, db.First(&u, 7).Error)
	assert.Equal(t, 10120, u.Quota)
}
