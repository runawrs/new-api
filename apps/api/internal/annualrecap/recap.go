// Package annualrecap owns the 2026 report. Only Claim writes outside its own tables.
package annualrecap

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/internal/common"
	"github.com/QuantumNous/new-api/internal/common/dbx"
	"github.com/shopspring/decimal"
)

const (
	// [Jan 1 midnight, Dec 31 08:00), Asia/Shanghai.
	year          = 2026
	start   int64 = 1767196800
	cutoff  int64 = 1798675200
	launch  int64 = cutoff + 5*60 // Dec 31 08:05, Asia/Shanghai.
	preWake int64 = 45            // Arm before the 15-second scheduler tick can miss cutoff.
)

var shanghai = time.FixedZone("UTC+8", 8*3600)

type Campaign struct {
	Year      int    `gorm:"primaryKey;autoIncrement:false"`
	Unit      string `gorm:"size:64"`
	Rate      string `gorm:"size:64"`
	Through   int64
	Rechecked bool
	Final     bool
}

type Snapshot struct {
	Year    int `gorm:"primaryKey;autoIncrement:false"`
	UserID  int `gorm:"primaryKey;autoIncrement:false"`
	Spend   int64
	Reward  int
	Credit  int
	Payload string `gorm:"type:text"`
	SeenAt  int64
	Pending bool   `gorm:"index"`
	Hold    string `gorm:"size:120"`
}

type Receipt struct {
	Year      int    `gorm:"primaryKey;autoIncrement:false"`
	UserID    int    `gorm:"primaryKey;autoIncrement:false"`
	Serial    string `gorm:"uniqueIndex;size:64"`
	Reward    int
	Credit    int
	ClaimedAt int64
	Logged    bool `gorm:"index"`
	RetryAt   int64
}

func (Campaign) TableName() string { return "annual_recap_campaigns" }

func (Snapshot) TableName() string { return "annual_recap_snapshots" }

func (Receipt) TableName() string { return "annual_recap_claims" }

func init() {
	dbx.RegisterMigrations(dbx.Migration{Model: &Campaign{}, Name: "AnnualRecapCampaign"}, dbx.Migration{Model: &Snapshot{}, Name: "AnnualRecapSnapshot"}, dbx.Migration{Model: &Receipt{}, Name: "AnnualRecapClaim"})
}

// A wallet unit is exactly one yuan in the 2026 recap, irrespective of site FX.
// Keep the stored rate as a guard against mixing incompatible snapshots.
const parityRate = "1"

type rates struct{ unit decimal.Decimal }

func (c Campaign) rates() (rates, error) {
	if c.Rate != parityRate {
		return rates{}, errors.New("annual recap requires a 1:1 wallet rate")
	}
	u, err := decimal.NewFromString(c.Unit)
	if err != nil || !u.IsPositive() {
		return rates{}, errors.New("invalid annual quota unit")
	}
	return rates{unit: u}, nil
}

func (r rates) fen(q int64) (int64, error) {
	f := decimal.NewFromInt(q).Shift(2).DivRound(r.unit, 0)
	if !f.BigInt().IsInt64() {
		return 0, errors.New("annual spend overflow")
	}
	return f.IntPart(), nil
}

func (r rates) quota(f int) (int, error) {
	q, err := common.QuotaFromDecimalStrict(decimal.NewFromInt(int64(f)).Shift(-2).Mul(r.unit).Round(0))
	back, e := r.fen(int64(q))
	if err != nil || e != nil || q <= 0 || back != int64(f) {
		return 0, errors.New("unrepresentable annual reward")
	}
	return q, nil
}

func band(f int64) (int, int) {
	switch {
	case f > 2997:
		return 300, 500
	case f > 997:
		return 50, 120
	case f > 97:
		return 10, 20
	}
	return 0, 0
}

func money(f int64) string { return decimal.NewFromInt(f).Shift(-2).StringFixed(2) }

func theme(model string) string {
	name := strings.ToLower(model)
	for _, key := range []string{"gemini", "claude", "deepseek", "openai"} {
		if strings.Contains(name, key) {
			return key
		}
	}
	if strings.Contains(name, "gpt") || strings.HasPrefix(name, "o3") || strings.HasPrefix(name, "o4") {
		return "openai"
	}
	return "star"
}

type day struct{ tokens, quota int64 }

type modelCount struct{ calls, tokens int64 }

type summary struct {
	days                        map[string]day
	models                      map[string]modelCount
	total, prev, first, longest int64
	latest                      string
	hold                        string
}

func newSummary() *summary { return &summary{days: map[string]day{}, models: map[string]modelCount{}} }

func (s *summary) add(at, q, tokens int64, model string, call bool) {
	d := time.Unix(at, 0).In(shanghai)
	key := d.Format("2006-01-02")
	v := s.days[key]
	if (q > 0 && s.total > math.MaxInt64-q) || (q < 0 && s.total < math.MinInt64-q) || tokens < 0 || v.tokens > math.MaxInt64-tokens {
		s.hold = "invalid usage totals"
		return
	}
	s.total += q
	v.quota += q
	v.tokens += tokens
	s.days[key] = v
	if !call {
		return
	}
	if model != "" {
		m := s.models[model]
		m.calls++
		m.tokens += tokens
		s.models[model] = m
	}
	if d.Hour() < 8 {
		s.latest = max(s.latest, d.Format("15:04"))
	}
	if at-s.prev >= 600 {
		s.first = at
	}
	s.longest = max(s.longest, at-s.first)
	s.prev = at
}

func (s *summary) build(uid int, r rates, topup string, previous int) (Snapshot, error) {
	row := Snapshot{Year: year, UserID: uid, Hold: s.hold}
	if s.total < 0 {
		row.Hold = "unmatched refund"
	}
	if row.Hold != "" {
		return row, nil
	}
	f, err := r.fen(s.total)
	if err != nil {
		return row, err
	}
	row.Spend = f
	lo, hi := band(f)
	if lo == 0 {
		return row, nil
	}
	if previous >= lo && previous <= hi {
		row.Reward = previous
	} else {
		n, e := rand.Int(rand.Reader, big.NewInt(int64(hi-lo+1)))
		if e != nil {
			return row, e
		}
		row.Reward = lo + int(n.Int64())
	}
	row.Credit, err = r.quota(row.Reward)
	if err != nil {
		return row, err
	}
	var peak, fav string
	for k, v := range s.days {
		if peak == "" || v.tokens > s.days[peak].tokens || (v.tokens == s.days[peak].tokens && k < peak) {
			peak = k
		}
	}
	for k, v := range s.models {
		best := s.models[fav]
		if v.calls > best.calls || v.calls == best.calls && (v.tokens > best.tokens || v.tokens == best.tokens && k < fav) {
			fav = k
		}
	}
	p := s.days[peak]
	spent, err := r.fen(max(0, p.quota))
	if err != nil {
		return row, err
	}
	date, _ := time.Parse("2006-01-02", peak)
	books := ""
	if size := common.GetEnvOrDefault("ANNUAL_RECAP_BOOK_TOKENS", 0); size > 0 && p.tokens > 0 {
		books = decimal.NewFromInt(p.tokens).DivRound(decimal.NewFromInt(int64(size)), 1).StringFixed(1)
	}
	payload, err := common.Marshal(common.H{
		"year": "2026", "daysUsed": len(s.days), "totalSpent": money(f), "totalRecharged": topup,
		"peakDate": date.Format("01 月 02 日"), "peakTokens": fmt.Sprint(p.tokens), "peakBooks": books, "peakDaySpent": money(spent),
		"latestTimeBefore8am": s.latest, "longestStreakText": fmt.Sprintf("%d 小时 %d 分", s.longest/3600, s.longest/60%60),
		"favoriteModelName": fav, "favoriteModelKey": theme(fav), "amount": money(int64(row.Reward)),
	})
	row.Payload = string(payload)
	return row, err
}
