package annualrecap

import (
	"context"
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/internal/common"
	"github.com/QuantumNous/new-api/internal/common/dbx"
	"github.com/QuantumNous/new-api/internal/common/quotacache"
	"github.com/QuantumNous/new-api/internal/identity"
	"github.com/QuantumNous/new-api/internal/usage"
	"gorm.io/gorm"
)

var unavailable = errors.New("annual recap unavailable")
var capacity = errors.New("wallet limit exceeded")

func ready(db *gorm.DB, id int, now int64) (Snapshot, error) {
	var row Snapshot
	if id <= 0 || !open(now) {
		return row, unavailable
	}
	var c Campaign
	if err := db.Where("year = ?", year).Find(&c).Error; err != nil {
		return row, err
	}
	if !c.Final {
		return row, errPending
	}
	if err := db.Where("year = ? AND user_id = ?", year, id).Find(&row).Error; err != nil {
		return row, err
	}
	if row.Pending || !c.Rechecked && row.Reward == 0 {
		return row, errPending
	}
	lo, hi := band(row.Spend)
	if row.Hold != "" || lo == 0 || row.Reward < lo || row.Reward > hi || row.Credit <= 0 {
		return row, unavailable
	}
	rates, err := c.rates()
	if err != nil {
		return row, err
	}
	q, err := rates.quota(row.Reward)
	if err != nil || q != row.Credit {
		return row, unavailable
	}
	return row, nil
}

func (r Receipt) log(username string) *usage.Log {
	return &usage.Log{UserId: r.UserID, Username: username, Type: usage.LogTypeSystem, CreatedAt: r.ClaimedAt, RequestId: r.Serial, Content: fmt.Sprintf("2026 年度回响礼包已领取，余额增加 ¥%s，流水号 %s", money(int64(r.Reward)), r.Serial)}
}

func claim(ctx context.Context, id int, now int64) (Receipt, error) {
	db := dbx.DB.WithContext(ctx)
	var result Receipt
	var attempted bool
	err := db.Transaction(func(tx *gorm.DB) error {
		row, err := ready(tx, id, now)
		if err != nil {
			return err
		}
		result = Receipt{Year: year, UserID: id, Serial: fmt.Sprintf("AR26-%d", id), ClaimedAt: now, Reward: row.Reward, Credit: row.Credit, Logged: dbx.DB == dbx.LogDB}
		attempted = true
		inserted := tx.Create(&result)
		if inserted.Error != nil {
			return inserted.Error
		}
		if inserted.RowsAffected != 1 {
			return unavailable
		}
		// No top-up hooks, invitation commission, or asynchronous write batching.
		update := identity.UserQuery(tx).Where("id = ? AND status = ? AND quota <= ?", id, common.UserStatusEnabled, common.MaxQuota-1-row.Credit).UpdateColumn("quota", gorm.Expr("quota + ?", row.Credit))
		if update.Error != nil {
			return update.Error
		}
		if update.RowsAffected != 1 {
			return capacity
		}
		if result.Logged {
			var user identity.User
			if err = tx.Select("username").Where("id = ?", id).Take(&user).Error; err != nil {
				return err
			}
			if err = tx.Create(result.log(user.Username)).Error; err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		if !attempted {
			return Receipt{}, err
		}
		var existing Receipt
		if lookup := db.Where("year = ? AND user_id = ?", year, id).Find(&existing); lookup.Error == nil && lookup.RowsAffected == 1 {
			return existing, nil
		}
		return Receipt{}, err
	}
	quotacache.SyncCredit(id, result.Credit, "annual recap")
	if !result.Logged {
		if err = deliver(ctx, result, now); err != nil {
			common.SysError("annual receipt queued: " + err.Error())
		}
	}
	return result, nil
}

func deliver(ctx context.Context, r Receipt, now int64) error {
	db := dbx.DB.WithContext(ctx)
	// A lease coordinates the request path with the retry worker in split DB deployments.
	lock := db.Model(&Receipt{}).Where("serial = ? AND logged = ? AND retry_at <= ?", r.Serial, false, now).Update("retry_at", now+120)
	if lock.Error != nil || lock.RowsAffected == 0 {
		return lock.Error
	}
	logDB := dbx.LogDB.WithContext(ctx)
	var n int64
	if err := logDB.Model(&usage.Log{}).Where("user_id = ? AND type = ? AND request_id = ?", r.UserID, usage.LogTypeSystem, r.Serial).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		var user identity.User
		if err := db.Unscoped().Select("username").Where("id = ?", r.UserID).Find(&user).Error; err != nil {
			return err
		}
		if err := logDB.Create(r.log(user.Username)).Error; err != nil {
			return err
		}
	}
	return db.Model(&Receipt{}).Where("serial = ?", r.Serial).Update("logged", true).Error
}

func deliverPending(ctx context.Context, now int64) error {
	var entries []Receipt
	if err := dbx.DB.WithContext(ctx).Where("logged = ? AND retry_at <= ?", false, now).Limit(100).Find(&entries).Error; err != nil {
		return err
	}
	var last error
	for _, r := range entries {
		if err := deliver(ctx, r, now); err != nil {
			last = err
		}
	}
	return last
}
