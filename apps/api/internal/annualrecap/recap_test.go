package annualrecap

import (
	"context"
	"sync"
	"testing"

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
	t.Setenv("ANNUAL_RECAP_MODE", "live")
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

func TestFenThresholds(t *testing.T) {
	for _, tc := range [][3]int{{97, 0, 0}, {98, 10, 20}, {100, 10, 20}, {997, 10, 20}, {998, 50, 120}, {1000, 50, 120}, {2997, 50, 120}, {2998, 300, 500}, {3000, 300, 500}} {
		lo, hi := band(int64(tc[0]))
		assert.Equal(t, tc[1], lo)
		assert.Equal(t, tc[2], hi)
	}
	r, err := (Campaign{Unit: "500000", Rate: "7.3"}).rates()
	require.NoError(t, err)
	for _, fen := range []int{10, 20, 50, 120, 300, 500} {
		q, err := r.quota(fen)
		require.NoError(t, err)
		f, err := r.fen(int64(q))
		require.NoError(t, err)
		assert.Equal(t, int64(fen), f)
	}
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
	require.NoError(t, prepare(ctx, cutoff-600))
	_, err := ready(db, 7, cutoff-1)
	require.Error(t, err)
	require.NoError(t, prepare(ctx, cutoff))
	row, err := ready(db, 7, cutoff)
	require.NoError(t, err)
	assert.EqualValues(t, 995, row.Spend)
	assert.Contains(t, row.Payload, "7 分")
	assert.Contains(t, row.Payload, "claude")
	_, err = ready(db, 8, cutoff)
	assert.ErrorIs(t, err, errPending)
	require.NoError(t, db.Create(&usage.Log{UserId: 11, Type: 2, Quota: 300000, CreatedAt: cutoff - 1}).Error)
	_, err = ready(db, 9, cutoff)
	assert.ErrorIs(t, err, errPending)
	require.NoError(t, prepare(ctx, cutoff+31))
	_, err = ready(db, 8, cutoff+31)
	assert.ErrorIs(t, err, unavailable)
	first, err := ready(db, 11, cutoff+31)
	require.NoError(t, err)
	assert.EqualValues(t, 3000, first.Spend)
	late, err := ready(db, 9, cutoff+31)
	require.NoError(t, err)
	assert.EqualValues(t, 98, late.Spend)
	rounded, err := ready(db, 10, cutoff+31)
	require.NoError(t, err)
	assert.EqualValues(t, 98, rounded.Spend)
	require.NoError(t, prepare(ctx, cutoff+600))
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
	require.NoError(t, prepare(context.Background(), cutoff+90))
	row, err := ready(db, 7, cutoff+90)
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
			receipt, err := claim(context.Background(), 7, cutoff)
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
	_, err := claim(context.Background(), 8, cutoff)
	assert.ErrorIs(t, err, unavailable)
}

func TestOverflowAndLogFailureRollBack(t *testing.T) {
	db := fixture(t)
	eligible(t, db)
	require.NoError(t, db.Model(&identity.User{}).Where("id=7").Update("quota", common.MaxQuota-10).Error)
	_, err := claim(context.Background(), 7, cutoff)
	assert.ErrorIs(t, err, capacity)
	require.NoError(t, db.Model(&identity.User{}).Where("id=7").Update("quota", 120).Error)
	require.NoError(t, db.Migrator().DropTable(&usage.Log{}))
	_, err = claim(context.Background(), 7, cutoff)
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
	_, err := claim(ctx, 7, cutoff)
	require.NoError(t, err)
	require.NoError(t, dbx.LogDB.AutoMigrate(&usage.Log{}))
	require.NoError(t, deliverPending(ctx, cutoff+150))
	require.NoError(t, deliverPending(ctx, cutoff+300))
	_, err = claim(ctx, 7, cutoff+500)
	require.NoError(t, err)
	var count int64
	require.NoError(t, dbx.LogDB.Model(&usage.Log{}).Count(&count).Error)
	assert.EqualValues(t, 1, count)
	var u identity.User
	require.NoError(t, db.First(&u, 7).Error)
	assert.Equal(t, 10120, u.Quota)
}
