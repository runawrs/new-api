package billing

import (
	"errors"

	"github.com/QuantumNous/new-api/internal/common/dbx"
	"github.com/QuantumNous/new-api/internal/identity"
	"gorm.io/gorm"
)

// SettleTaskSubscriptionTx keeps the subscription, wallet and caller's task
// marker in one transaction. The returned wallet charge is signed: a refund
// unwinds the task's own wallet share before returning quota to the plan.
func SettleTaskSubscriptionTx(tx *gorm.DB, userID, subscriptionID, counterID int, delta, previousOverflow int64) (int64, error) {
	if userID <= 0 || subscriptionID <= 0 || previousOverflow < 0 {
		return 0, errors.New("invalid task subscription")
	}
	var sub UserSubscription
	if err := dbx.LockForUpdate(tx).Where("id = ? AND user_id = ?", subscriptionID, userID).First(&sub).Error; err != nil {
		return 0, err
	}

	wallet := max(min(delta, 0), -previousOverflow)
	remaining := delta - wallet
	var row SubscriptionRequestCounter
	if counterID > 0 {
		if err := dbx.LockForUpdate(tx).Where("id = ? AND user_subscription_id = ?", counterID, subscriptionID).First(&row).Error; err != nil {
			return 0, err
		}
	}
	if counterID > 0 && row.Measure == SubscriptionMeasureQuota {
		wallet += settleSubscriptionUsage(row.Total, &row.Used, remaining)
		if err := tx.Save(&row).Error; err != nil {
			return 0, err
		}
	} else {
		wallet += settleSubscriptionUsage(sub.AmountTotal, &sub.AmountUsed, remaining)
		if err := tx.Save(&sub).Error; err != nil {
			return 0, err
		}
		if counterID > 0 {
			settleSubscriptionUsage(0, &row.QuotaUsed, delta-wallet)
			if err := tx.Save(&row).Error; err != nil {
				return 0, err
			}
		}
	}
	if wallet != 0 {
		result := identity.UserQuery(tx).Where("id = ?", userID).Update("quota", gorm.Expr("quota - ?", wallet))
		if result.Error != nil {
			return 0, result.Error
		}
		if result.RowsAffected != 1 {
			return 0, gorm.ErrRecordNotFound
		}
	}
	return wallet, nil
}
