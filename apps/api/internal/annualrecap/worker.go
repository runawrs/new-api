package annualrecap

import (
	"context"
	"errors"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/internal/billing"
	"github.com/QuantumNous/new-api/internal/common"
	"github.com/QuantumNous/new-api/internal/common/dbx"
	"github.com/QuantumNous/new-api/internal/task"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// The one-off campaign runs automatically. Preserve explicit operator overrides.
func live() bool {
	mode := os.Getenv("ANNUAL_RECAP_MODE")
	return mode == "" || mode == "live"
}

func enabled() bool { return live() || os.Getenv("ANNUAL_RECAP_MODE") == "preview" }

func open(now int64) bool {
	end := common.GetEnvOrDefault("ANNUAL_RECAP_CLOSE_AT", 0)
	return live() && now >= launch && (end == 0 || now < int64(end))
}

func ShouldRun() bool {
	now := clock().Unix()
	if !enabled() || now < cutoff-preWake {
		return false
	}
	var c Campaign
	if dbx.DB.Where("year = ?", year).Find(&c).Error != nil || !c.Final || !c.Rechecked {
		return true
	}
	var n int64
	if dbx.DB.Model(&Snapshot{}).Where("year = ? AND pending = ?", year, true).Limit(1).Count(&n).Error != nil || n > 0 {
		return true
	}
	return dbx.DB.Model(&Receipt{}).Where("logged = ? AND retry_at <= ?", false, now).Count(&n).Error == nil && n > 0
}

func Interval() time.Duration { return 15 * time.Second }

func newCampaign() Campaign {
	return Campaign{Year: year, Unit: strconv.FormatFloat(common.QuotaPerUnit, 'f', -1, 64), Rate: parityRate}
}

func campaign(db *gorm.DB) (Campaign, error) {
	c := newCampaign()
	if err := db.Where("year = ?", year).FirstOrCreate(&c).Error; err != nil {
		return c, err
	}
	r, err := c.rates()
	if err != nil {
		return c, err
	}
	for _, bounds := range [][2]int{{10, 20}, {50, 120}, {300, 500}} {
		for f := bounds[0]; f <= bounds[1]; f++ {
			if _, err = r.quota(f); err != nil {
				return c, err
			}
		}
	}
	return c, nil
}

// Discover candidate users, including task settlements and late refunds.
func changed(ctx context.Context, since, until int64) ([]int, error) {
	db := dbx.DB.WithContext(ctx)
	queries := []*gorm.DB{
		logs(ctx, since, until),
		db.Model(&billing.TopUp{}).Where("complete_time >= ? AND complete_time < ?", since, until),
		db.Model(&task.Task{}).Where("finish_time >= ? AND finish_time < ?", since, until),
		db.Model(&task.Midjourney{}).Where("(finish_time >= ? AND finish_time < ?) OR (finish_time >= ? AND finish_time < ?)", since, until, since*1000, until*1000),
	}
	var ids []int
	for _, q := range queries {
		var users []int
		if err := q.Distinct("user_id").Pluck("user_id", &users).Error; err != nil {
			return nil, err
		}
		ids = append(ids, users...)
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

func recalculate(ctx context.Context, db *gorm.DB, c Campaign, ids []int, until int64) error {
	r, err := c.rates()
	if err != nil {
		return err
	}
	batch, err := collect(ctx, ids, until, r)
	if err != nil {
		return err
	}
	var prev []Snapshot
	if err = db.Select("user_id", "reward", "pending").Where("year = ? AND user_id IN ?", year, ids).Find(&prev).Error; err != nil {
		return err
	}
	old := map[int]int{}
	for _, s := range prev {
		old[s.UserID] = s.Reward
	}
	rows := make([]Snapshot, 0, len(ids))
	for _, id := range ids {
		row, e := batch[id].snapshot(id, r, old[id])
		if e != nil {
			return e
		}
		rows = append(rows, row)
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var current Campaign
		if e := dbx.LockForUpdate(tx).Where("year = ?", year).Take(&current).Error; e != nil {
			return e
		}
		if !current.Final || current.Rechecked != c.Rechecked {
			return errors.New("annual build superseded")
		}
		for i := range rows {
			row := &rows[i]
			if e := tx.Model(&Snapshot{}).Where("year = ? AND user_id = ? AND pending = ?", year, row.UserID, true).Select("spend", "reward", "credit", "payload", "pending", "hold").Updates(row).Error; e != nil {
				return e
			}
		}
		return nil
	})
}

// Seed the durable work queue at 08:00, then reconcile the final window once
// after the log ingestion allowance. Only the short discovery phase is shared.
// Each subsequent batch commits independently and clears its own pending flags.
func enqueue(ctx context.Context, db *gorm.DB, c Campaign, recheck bool, lag int64) error {
	from := start
	if recheck {
		from = max(start, cutoff-max(300, lag))
	}
	ids, err := changed(ctx, from, cutoff)
	if err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var guard Campaign
		if err := dbx.LockForUpdate(tx).Where("year = ?", year).Take(&guard).Error; err != nil {
			return err
		}
		if guard.Final != c.Final || guard.Rechecked != c.Rechecked {
			return errors.New("annual queue superseded")
		}
		for chunk := range slices.Chunk(ids, 64) {
			rows := make([]Snapshot, 0, len(chunk))
			for _, id := range chunk {
				rows = append(rows, Snapshot{Year: year, UserID: id, Pending: true})
			}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "year"}, {Name: "user_id"}},
				DoUpdates: clause.Assignments(map[string]any{"pending": true}),
			}).Create(&rows).Error; err != nil {
				return err
			}
		}
		return tx.Model(&Campaign{}).Where("year = ?", year).Updates(map[string]any{
			"final": true, "through": cutoff, "rechecked": recheck,
		}).Error
	})
}

func prepare(ctx context.Context, now func() time.Time) error {
	if !enabled() || now().Unix() < cutoff {
		return nil
	}
	if !common.LogConsumeEnabled {
		return errors.New("annual recap requires consumption logs")
	}
	db := dbx.DB.WithContext(ctx)
	c, err := campaign(db)
	if err != nil {
		return err
	}
	lag := int64(max(0, common.GetEnvOrDefault("ANNUAL_RECAP_LAG_SECONDS", 30)))
	if !c.Final {
		if err := enqueue(ctx, db, c, false, lag); err != nil {
			return err
		}
		c.Final = true
	}
	for {
		// Do not wait for a large annual backlog to drain before checking late writes.
		if !c.Rechecked && now().Unix()-cutoff >= lag {
			if err := enqueue(ctx, db, c, true, lag); err != nil {
				return err
			}
			c.Rechecked = true
		}
		var ids []int
		err = db.Model(&Snapshot{}).Where("year = ? AND pending = ?", year, true).Order("user_id").Limit(32).Pluck("user_id", &ids).Error
		if err != nil || len(ids) == 0 {
			return err
		}
		if err = recalculate(ctx, db, c, ids, cutoff); err != nil {
			return err
		}
	}
}

func Run(ctx context.Context) (any, error) {
	now := clock()
	if !enabled() || now.Unix() < cutoff-preWake {
		return nil, nil
	}
	if now.Unix() < cutoff {
		timer := time.NewTimer(time.Unix(cutoff, 0).Sub(now))
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
			now = clock()
		}
	}
	if now.Unix() < cutoff || !enabled() {
		return nil, nil
	}
	logErr := deliverPending(ctx, now.Unix())
	if err := prepare(ctx, clock); err != nil {
		return nil, err
	}
	type Total struct {
		Reward int
		Users  int64
	}
	var totals []Total
	err := dbx.DB.WithContext(ctx).Model(&Snapshot{}).Select("reward, COUNT(*) AS users").Where("year = ? AND pending = ? AND hold = ?", year, false, "").Group("reward").Scan(&totals).Error
	if err != nil {
		return nil, err
	}
	var count [4]int64
	var fen int64
	for _, t := range totals {
		idx := 0
		switch {
		case t.Reward >= 300:
			idx = 3
		case t.Reward >= 50:
			idx = 2
		case t.Reward > 0:
			idx = 1
		}
		count[idx] += t.Users
		fen += int64(t.Reward) * t.Users
	}
	var held, pending int64
	for _, item := range []struct {
		filter string
		arg    any
		dest   *int64
	}{{"hold <> ?", "", &held}, {"pending = ?", true, &pending}} {
		if e := dbx.DB.WithContext(ctx).Model(&Snapshot{}).Where("year = ?", year).Where(item.filter, item.arg).Count(item.dest).Error; e != nil {
			return nil, e
		}
	}
	return common.H{"held": held, "pending": pending, "ineligible": count[0], "low": count[1], "middle": count[2], "high": count[3], "reward_fen": fen}, logErr
}
