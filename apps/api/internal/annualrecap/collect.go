package annualrecap

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/internal/billing"
	"github.com/QuantumNous/new-api/internal/common"
	"github.com/QuantumNous/new-api/internal/common/dbx"
	"github.com/QuantumNous/new-api/internal/task"
	"github.com/QuantumNous/new-api/internal/usage"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

type event struct {
	at, quota, tokens int64
	model             string
	call              bool
}

type extra struct {
	IsTask bool   `json:"is_task"`
	ID     string `json:"task_id"`
	Path   string `json:"request_path"`
	Fee    bool   `json:"violation_fee"`
	Failed bool   `json:"settlement_failed"`
}

type account struct {
	events               []event
	topup                decimal.Decimal
	taskNet, taskBalance int64
	tasks                int
	hold                 string
	seen                 map[string]bool
}

func (a *account) record(l usage.Log) {
	var x extra
	if l.Other != "" && common.UnmarshalJsonStr(l.Other, &x) != nil {
		a.hold = "unreadable usage metadata"
		return
	}
	if x.Fee {
		return
	}
	if l.Quota < 0 || x.Failed {
		a.hold = "unverified settlement"
		return
	}
	if l.RequestId != "" {
		k := fmt.Sprintf("%d/%s", l.Type, l.RequestId)
		if a.seen[k] {
			a.hold = "duplicate request"
			return
		}
		a.seen[k] = true
	}
	q := int64(l.Quota)
	if l.Type == usage.LogTypeRefund {
		q = -q
	}
	// Task logs include a reservation, then zero or more signed adjustments.
	// Reconcile the pool and emit only the final successful rows, once each.
	if x.IsTask || x.ID != "" || strings.Contains(x.Path, "/mj/") || strings.HasPrefix(l.ModelName, "mj_") || l.ModelName == "swap_face" {
		a.taskNet += q
		if l.Type == usage.LogTypeConsume && x.ID == "" {
			a.tasks++
		}
		return
	}
	a.events = append(a.events, event{l.CreatedAt, q, int64(l.PromptTokens) + int64(l.CompletionTokens), l.ModelName, l.Type == usage.LogTypeConsume})
}

func (a *account) task(at, submitted int64, q int, model, status string, until int64) {
	if at > 1e11 {
		at /= 1000
	}
	if submitted > 1e11 {
		submitted /= 1000
	}
	if submitted >= start && submitted < until {
		a.taskBalance += int64(q)
		if q > 0 {
			a.tasks--
		}
	}
	if submitted >= until {
		return
	}
	if status == "FAILURE" && q > 0 && at < until {
		a.hold = "task refund unresolved"
	}
	if status != "SUCCESS" || at >= until || q <= 0 {
		return
	}
	if at == 0 {
		a.hold = "missing settlement time"
		return
	}
	if at >= start {
		a.events = append(a.events, event{at, int64(q), 0, model, true})
	}
}

func (a *account) snapshot(uid int, r rates, prior int) (Snapshot, error) {
	s := newSummary()
	s.hold = a.hold
	if a.taskBalance != a.taskNet || a.tasks < 0 {
		s.hold = "task ledger mismatch"
	}
	sort.SliceStable(a.events, func(i, j int) bool { return a.events[i].at < a.events[j].at })
	for _, e := range a.events {
		s.add(e.at, e.quota, e.tokens, e.model, e.call)
	}
	return s.build(uid, r, a.topup.Mul(r.rate).Shift(-2).StringFixed(2), prior)
}

func logs(ctx context.Context, from, to int64) *gorm.DB {
	return dbx.LogDB.WithContext(ctx).Model(&usage.Log{}).Where("created_at >= ? AND created_at < ? AND type IN ? AND user_id > 0", from, to, []int{usage.LogTypeConsume, usage.LogTypeRefund})
}

func collect(ctx context.Context, ids []int, until int64, r rates) (map[int]*account, error) {
	batch := map[int]*account{}
	for _, id := range ids {
		batch[id] = &account{seen: map[string]bool{}}
	}
	db := dbx.DB.WithContext(ctx)
	query := logs(ctx, start, until).Where("user_id IN ?", ids).Select("user_id", "type", "created_at", "quota", "prompt_tokens", "completion_tokens", "model_name", "request_id", "other")
	rows, err := query.Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var l usage.Log
		if err = query.ScanRows(rows, &l); err != nil {
			return nil, err
		}
		batch[l.UserId].record(l)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	var jobs []task.Task
	if err = db.Select("user_id", "status", "submit_time", "finish_time", "quota", "properties").Where("user_id IN ? AND (submit_time >= ? OR finish_time >= ?)", ids, start, start).Find(&jobs).Error; err != nil {
		return nil, err
	}
	for _, j := range jobs {
		batch[j.UserId].task(j.FinishTime, j.SubmitTime, j.Quota, j.Properties.OriginModelName, string(j.Status), until)
	}
	var images []task.Midjourney
	if err = db.Select("user_id", "status", "submit_time", "finish_time", "quota", "action").Where("user_id IN ? AND (submit_time >= ? OR finish_time >= ?)", ids, start, start).Find(&images).Error; err != nil {
		return nil, err
	}
	for _, j := range images {
		batch[j.UserId].task(j.FinishTime, j.SubmitTime, j.Quota, "mj_"+strings.ToLower(j.Action), j.Status, until)
	}
	var loads []billing.TopUp
	subscriptions := db.Model(&billing.SubscriptionOrder{}).Select("trade_no").Where("user_id IN ? AND trade_no IS NOT NULL", ids)
	err = db.Where("user_id IN ? AND complete_time >= ? AND complete_time < ? AND status = ? AND trade_no NOT IN (?)", ids, start, until, common.TopUpStatusSuccess, subscriptions).Find(&loads).Error
	if err != nil {
		return nil, err
	}
	for _, t := range loads {
		value := decimal.NewFromInt(t.Amount)
		switch t.PaymentProvider {
		case billing.PaymentProviderStripe:
			value = decimal.NewFromFloat(t.Money)
		case billing.PaymentProviderCreem:
			value = value.Div(r.unit)
		case billing.PaymentProviderBalance:
			continue
		}
		a := batch[t.UserId]
		a.topup = a.topup.Add(value)
	}
	return batch, nil
}
