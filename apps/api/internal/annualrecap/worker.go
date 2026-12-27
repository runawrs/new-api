package annualrecap

import (
	"context"
	"errors"
	"os"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/internal/billing"
	"github.com/QuantumNous/new-api/internal/common"
	"github.com/QuantumNous/new-api/internal/common/dbx"
	"github.com/QuantumNous/new-api/internal/task"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func live() bool { return os.Getenv("ANNUAL_RECAP_MODE") == "live" }

func enabled() bool { return live() || os.Getenv("ANNUAL_RECAP_MODE") == "preview" }

func open(now int64) bool {
	end := common.GetEnvOrDefault("ANNUAL_RECAP_CLOSE_AT", 0)
	return live() && now >= cutoff && (end == 0 || now < int64(end))
}

func ShouldRun() bool {
	if !enabled() || time.Now().Unix() < start {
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
	return dbx.DB.Model(&Receipt{}).Where("logged = ? AND retry_at <= ?", false, time.Now().Unix()).Count(&n).Error == nil && n > 0
}

func Interval() time.Duration {
	left := cutoff - time.Now().Unix()
	if left > 3600 {
		return time.Hour
	}
	if left > 180 {
		return time.Minute
	}
	return 15 * time.Second
}

func campaign(db *gorm.DB) (Campaign, error) {
	c := Campaign{Year: year, Unit: strconv.FormatFloat(common.QuotaPerUnit, 'f', -1, 64), Rate: strconv.FormatFloat(billing.USDExchangeRate, 'f', -1, 64)}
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

// Only new activity can invalidate a prepared snapshot. Use an overlap for
// delayed inserts and replay complete user histories instead of adding deltas.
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
		if current.Final != c.Final || current.Through != c.Through {
			return errors.New("annual build superseded")
		}
		if c.Final {
			for i := range rows {
				row := &rows[i]
				if e := tx.Model(&Snapshot{}).Where("year = ? AND user_id = ? AND pending = ?", year, row.UserID, true).Select("spend", "reward", "credit", "payload", "pending", "hold").Updates(row).Error; e != nil {
					return e
				}
			}
			return nil
		}
		if e := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "year"}, {Name: "user_id"}}, DoUpdates: clause.AssignmentColumns([]string{"spend", "reward", "credit", "payload", "hold"})}).Create(&rows).Error; e != nil {
			return e
		}
		return tx.Model(&Campaign{}).Where("year = ?", year).Update("cursor", ids[len(ids)-1]).Error
	})
}

func prepare(ctx context.Context, now int64) error {
	if !common.LogConsumeEnabled {
		return errors.New("annual recap requires consumption logs")
	}
	db := dbx.DB.WithContext(ctx)
	c, err := campaign(db)
	if err != nil {
		return err
	}
	if !c.Final {
		until := min(now, cutoff)
		if now < cutoff {
			if c.BuildUntil == 0 {
				if e := db.Model(&Campaign{}).Where("year = ? AND final = ?", year, false).Update("build_until", until).Error; e != nil {
					return e
				}
			} else {
				until = c.BuildUntil
			}
		}
		from := max(start, c.Through-int64(max(300, common.GetEnvOrDefault("ANNUAL_RECAP_LAG_SECONDS", 30))))
		ids, e := changed(ctx, from, until)
		if e != nil {
			return e
		}
		if now < cutoff {
			if c.BuildUntil != 0 {
				ids = ids[sort.SearchInts(ids, c.Cursor+1):]
			}
			for chunk := range slices.Chunk(ids, 32) {
				if err = recalculate(ctx, db, c, chunk, until); err != nil {
					return err
				}
			}
			return db.Model(&Campaign{}).Where("year = ? AND final = ?", year, false).Updates(map[string]any{"through": until, "build_until": 0, "cursor": 0}).Error
		}
		// Publish untouched users in a single flip. New users and the final
		// overlapping window stay invisible until the lag allowance has elapsed.
		err = db.Transaction(func(tx *gorm.DB) error {
			var current Campaign
			if e := dbx.LockForUpdate(tx).Where("year = ?", year).Take(&current).Error; e != nil {
				return e
			}
			if current.Final {
				return nil
			}
			for chunk := range slices.Chunk(ids, 64) {
				pending := make([]Snapshot, 0, len(chunk))
				for _, id := range chunk {
					pending = append(pending, Snapshot{Year: year, UserID: id, Pending: true})
				}
				if e := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "year"}, {Name: "user_id"}}, DoUpdates: clause.Assignments(map[string]any{"pending": true})}).Create(&pending).Error; e != nil {
					return e
				}
			}
			return tx.Model(&Campaign{}).Where("year = ?", year).Updates(map[string]any{"final": true, "tail_from": from, "through": cutoff, "build_until": 0, "cursor": 0}).Error
		})
		if err != nil {
			return err
		}
		c.Final = true
		c.TailFrom = from
		c.Through = cutoff
	}
	if now < cutoff+int64(max(0, common.GetEnvOrDefault("ANNUAL_RECAP_LAG_SECONDS", 30))) {
		return nil
	}
	// A user may first appear in a delayed insert after the initial flip.
	if !c.Rechecked {
		ids, e := changed(ctx, max(start, c.TailFrom), cutoff)
		if e != nil {
			return e
		}
		e = db.Transaction(func(tx *gorm.DB) error {
			var guard Campaign
			if err := dbx.LockForUpdate(tx).Where("year = ?", year).Take(&guard).Error; err != nil {
				return err
			}
			if guard.Rechecked {
				return nil
			}
			for chunk := range slices.Chunk(ids, 64) {
				rows := make([]Snapshot, 0, len(chunk))
				for _, id := range chunk {
					rows = append(rows, Snapshot{Year: year, UserID: id, Pending: true})
				}
				if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&rows).Error; err != nil {
					return err
				}
				// Keep already published amounts immutable.
				if err := tx.Model(&Snapshot{}).Where("year = ? AND user_id IN ? AND reward = 0", year, chunk).Update("pending", true).Error; err != nil {
					return err
				}
			}
			return tx.Model(&Campaign{}).Where("year = ?", year).Update("rechecked", true).Error
		})
		if e != nil {
			return e
		}
	}
	for {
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
	now := time.Now().Unix()
	logErr := deliverPending(ctx, now)
	if remaining := cutoff - now; remaining > 0 && remaining <= 45 {
		timer := time.NewTimer(time.Until(time.Unix(cutoff, 0)))
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
			now = time.Now().Unix()
		}
	}
	if err := prepare(ctx, now); err != nil {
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
