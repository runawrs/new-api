package annualrecap

import (
	"errors"
	"time"

	"github.com/QuantumNous/new-api/internal/common"
	"github.com/QuantumNous/new-api/internal/common/dbx"
	"github.com/QuantumNous/new-api/internal/transport/contract"
)

var clock = time.Now

var errPending = errors.New("annual report pending")

func Status(c contract.Context) {
	now := clock().Unix()
	hidden := common.H{"visible": false}
	if earlyAccess(c.GetInt("id"), now) {
		common.CtxApiSuccess(c, common.H{"visible": true, "preview": true, "retryAfter": min(launch-now, 86400)})
		return
	}
	if live() && now < launch {
		hidden["retryAfter"] = min(launch-now, 86400)
		common.CtxApiSuccess(c, hidden)
		return
	}
	db := dbx.DB.WithContext(c.Context())
	row, err := ready(db, c.GetInt("id"), now)
	if err != nil {
		if !errors.Is(err, unavailable) {
			hidden["retryAfter"] = 15
			if now >= launch && now < launch+10 {
				hidden["retryAfter"] = 1
			}
		}
		common.CtxApiSuccess(c, hidden)
		return
	}
	var receipt Receipt
	if err = db.Where("year = ? AND user_id = ?", year, row.UserID).Find(&receipt).Error; err != nil {
		common.CtxApiErrorMsg(c, "unavailable")
		return
	}
	common.CtxApiSuccess(c, common.H{"visible": true, "auto": row.SeenAt == 0 && receipt.UserID == 0, "claimed": receipt.UserID != 0})
}

func Seen(c contract.Context) {
	now := clock().Unix()
	db := dbx.DB.WithContext(c.Context())
	row, err := ready(db, c.GetInt("id"), now)
	if err != nil {
		common.CtxApiErrorMsg(c, "unavailable")
		return
	}
	result := db.Model(&Snapshot{}).Where("year = ? AND user_id = ? AND seen_at = 0", year, row.UserID).Update("seen_at", now)
	common.CtxApiSuccess(c, common.H{"show": result.Error == nil && result.RowsAffected == 1})
}

func Report(c contract.Context) {
	now, id := clock().Unix(), c.GetInt("id")
	if earlyAccess(id, now) {
		data, err := previewReport(c.Context(), now)
		if err != nil {
			common.CtxApiErrorMsg(c, "unavailable")
			return
		}
		common.CtxApiSuccess(c, data)
		return
	}
	db := dbx.DB.WithContext(c.Context())
	row, err := ready(db, id, now)
	var data common.H
	if err != nil || common.UnmarshalJsonStr(row.Payload, &data) != nil || data == nil {
		common.CtxApiErrorMsg(c, "unavailable")
		return
	}
	var receipt Receipt
	if err = db.Where("year = ? AND user_id = ?", year, row.UserID).Find(&receipt).Error; err != nil {
		common.CtxApiErrorMsg(c, "unavailable")
		return
	}
	data["claimed"] = receipt.UserID != 0
	data["amount"] = money(int64(row.Reward))
	common.CtxApiSuccess(c, data)
}

func Claim(c contract.Context) {
	r, err := claim(c.Context(), c.GetInt("id"), clock().Unix())
	if errors.Is(err, capacity) {
		common.CtxApiErrorMsg(c, "wallet_limit")
		return
	}
	if err != nil {
		if !errors.Is(err, unavailable) {
			common.SysError("annual claim: " + err.Error())
		}
		common.CtxApiErrorMsg(c, "unavailable")
		return
	}
	common.CtxApiSuccess(c, common.H{"claimed": true, "amount": money(int64(r.Reward)), "receipt": r.Serial, "claimedAt": r.ClaimedAt})
}
