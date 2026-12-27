package identity

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"math"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/internal/common"
	"github.com/QuantumNous/new-api/internal/common/dbx"
	"gorm.io/gorm"
)

const (
	OAuthParent = 1
	oauthArchive = 2
	oauthPrefix = "oauth:"
)

var errGrantConflict = errors.New("stale grant")

type OAuthClient struct {
	ID         string `gorm:"type:varchar(64);primaryKey" json:"client_id"`
	Name       string `gorm:"type:varchar(100)" json:"name"`
	Callbacks  string `gorm:"type:text" json:"redirect_uris"`
	SecretHash string `gorm:"type:char(64)" json:"-"`
	Enabled    bool   `json:"enabled"`
	AllowKeys  bool   `json:"allow_keys"`
	Version    int64  `json:"version"`
}

func (OAuthClient) TableName() string { return "oauth_clients" }

type OAuthGrant struct {
	ID       int    `json:"grant_id"`
	UserID   int    `gorm:"uniqueIndex:ux_oauth_owner" json:"-"`
	ClientID string `gorm:"type:varchar(64);uniqueIndex:ux_oauth_owner" json:"client_id"`
	Subject  string `gorm:"type:varchar(64);uniqueIndex" json:"-"`
	ParentID *int   `gorm:"uniqueIndex" json:"parent_id"`
	Version  int64  `json:"version"`
	Revoked  bool   `json:"-"`
}

func (OAuthGrant) TableName() string { return "oauth_grants" }

type OAuthAccess struct {
	Digest        string `gorm:"primaryKey;type:char(64)"`
	CodeHash      string `gorm:"type:char(64);index"`
	GrantID       int    `gorm:"index"`
	UserID        int    `gorm:"index"`
	ClientID      string `gorm:"type:varchar(64)"`
	ClientVersion int64
	Version       int64
	Keys          bool
	Expires       int64 `gorm:"index"`
}

func (OAuthAccess) TableName() string { return "oauth_access_tokens" }

type OAuthGroupKey struct {
	ID          int
	UserID      int    `gorm:"index"`
	ParentID    int    `gorm:"uniqueIndex:ux_oauth_group"`
	Fingerprint string `gorm:"type:char(64);uniqueIndex:ux_oauth_group"`
	Name        string `gorm:"type:varchar(191)"`
	Digest      *string `gorm:"type:char(64);uniqueIndex"`
	Generation  int64
	Removed     bool
	IssuedAt    int64
}

func (OAuthGroupKey) TableName() string { return "oauth_group_keys" }

type OAuthEvent struct {
	ID        int64
	UserID    int `gorm:"index"`
	GrantID   int
	ClientID  string `gorm:"type:varchar(64)"`
	Version   int64
	ParentID  int
	Action    string `gorm:"type:varchar(32)"`
	GroupName string `gorm:"type:varchar(191)"`
	CreatedAt int64
}

func (OAuthEvent) TableName() string { return "oauth_grant_events" }

func (g OAuthGrant) record(tx *gorm.DB, action, group string) error {
	e := OAuthEvent{UserID: g.UserID, GrantID: g.ID, ClientID: g.ClientID, Version: g.Version, Action: action, GroupName: group}
	if g.ParentID != nil {
		e.ParentID = *g.ParentID
	}
	return tx.Create(&e).Error
}

func oauthRandom() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func oauthHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func oauthDigest(kind, value string) string {
	return common.GenerateHMACWithKey([]byte("oauth2:"+kind+":"+common.SessionSecret), value)
}

func oauthKeysEnabled() bool {
	return os.Getenv("OAUTH2_ENABLED") == "1" && os.Getenv("OAUTH2_GROUP_KEYS") == "1" && oauthIssuer() != "" && os.Getenv("SESSION_SECRET") != ""
}

func oauthGroupAllowed(userGroup, group string) bool {
	return group != "" && group != "auto" && len(group) <= 191 && isUserSelectableGroup(userGroup, group)
}

type oauthPolicy struct {
	Groups     *[]string `json:"groups"`
	Models     *[]string `json:"models"`
	Limited    *bool     `json:"model_limits_enabled"`
	Unlimited  *bool     `json:"unlimited_quota"`
	Amount     *float64  `json:"remain_quota_display"`
	Balance    *int64    `json:"quota_version"`
	Expires    *int64    `json:"expired_time"`
	IPs        *string   `json:"allow_ips"`
	Setting    *string   `json:"setting"`
	Enabled    *bool     `json:"enabled"`
}

func (p oauthPolicy) apply(t *Token, first bool) error {
	if first && (p.Groups == nil || len(*p.Groups) == 0 || p.Unlimited == nil || p.Limited == nil || p.Expires == nil) {
		return ErrAuthFlowInvalid
	}
	if p.Expires != nil {
		if *p.Expires != -1 && *p.Expires <= time.Now().Unix() {
			return ErrAuthFlowInvalid
		}
		t.ExpiredTime = *p.Expires
	}
	if p.Enabled != nil {
		t.Status = common.TokenStatusDisabled
		if *p.Enabled {
			t.Status = common.TokenStatusEnabled
		}
	}
	if p.Setting != nil {
		setting, err := NormalizeTokenSetting(*p.Setting)
		if err != nil {
			return ErrAuthFlowInvalid
		}
		t.Setting = setting
	}
	if p.IPs != nil {
		t.AllowIps = p.IPs
		for _, ip := range t.GetIpLimits() {
			if _, err := netip.ParseAddr(ip); err != nil {
				if _, err = netip.ParsePrefix(ip); err != nil {
					return ErrAuthFlowInvalid
				}
			}
		}
	}
	if p.Limited != nil {
		t.ModelLimitsEnabled = *p.Limited
	}
	if p.Models != nil {
		for _, m := range *p.Models {
			if m == "" || strings.ContainsAny(m, ",\r\n") {
				return ErrAuthFlowInvalid
			}
		}
		t.ModelLimits = strings.Join(*p.Models, ",")
	}
	if first && t.ModelLimitsEnabled && t.ModelLimits == "" {
		return ErrAuthFlowInvalid
	}
	if p.Amount != nil || p.Unlimited != nil {
		if !first && (p.Balance == nil || *p.Balance != t.QuotaVersion) {
			return errGrantConflict
		}
		if p.Unlimited != nil {
			if !*p.Unlimited && (first || t.UnlimitedQuota) && p.Amount == nil {
				return ErrAuthFlowInvalid
			}
			t.UnlimitedQuota = *p.Unlimited
		}
		if p.Amount != nil {
			v := *p.Amount
			if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) || t.UnlimitedQuota {
				return ErrAuthFlowInvalid
			}
			t.RemainQuota = quotaFromDisplayAmount(v)
			if (first && t.RemainQuota == 0) || t.RemainQuota < 0 || t.RemainQuota >= math.MaxInt32 {
				return ErrAuthFlowInvalid
			}
		}
		t.QuotaVersion++
	}
	return nil
}

func (g *OAuthGrant) setGroups(tx *gorm.DB, userGroup string, groups []string) error {
	var rows []OAuthGroupKey
	if err := dbx.LockForUpdate(tx).Where("parent_id = ?", *g.ParentID).Find(&rows).Error; err != nil {
		return err
	}
	wanted := map[string]bool{}
	for _, name := range groups {
		if wanted[name] || !oauthGroupAllowed(userGroup, name) {
			return ErrAuthFlowInvalid
		}
		wanted[name] = true
	}
	for _, row := range rows {
		keep := wanted[row.Name]
		delete(wanted, row.Name)
		if row.Removed != keep {
			continue
		}
		row.Removed, row.Digest, row.IssuedAt = !keep, nil, 0
		row.Generation++
		if err := tx.Save(&row).Error; err != nil {
			return err
		}
		action := "remove"
		if keep {
			action = "restore"
		}
		if err := g.record(tx, action, row.Name); err != nil {
			return err
		}
	}
	for name := range wanted {
		row := OAuthGroupKey{UserID: g.UserID, ParentID: *g.ParentID, Fingerprint: oauthHash(name), Name: name, Generation: 1}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		if err := g.record(tx, "add", name); err != nil {
			return err
		}
	}
	return nil
}

func (g *OAuthGrant) advance(tx *gorm.DB) error {
	result := tx.Model(&OAuthGrant{}).Where("id = ? AND version = ?", g.ID, g.Version).
		Updates(map[string]any{"version": g.Version+1, "parent_id": g.ParentID, "revoked": g.Revoked})
	if result.Error != nil || result.RowsAffected != 1 {
		return errGrantConflict
	}
	g.Version++
	return tx.Where("grant_id = ?", g.ID).Delete(&OAuthAccess{}).Error
}

func (g *OAuthGrant) revoke(tx *gorm.DB) error {
	if g.ParentID != nil {
		if err := tx.Model(&Token{}).Where("id = ? AND kind = ?", *g.ParentID, OAuthParent).
			Updates(map[string]any{"kind": oauthArchive, "status": common.TokenStatusDisabled}).Error; err != nil {
			return err
		}
		if err := tx.Model(&OAuthGroupKey{}).Where("parent_id = ?", *g.ParentID).
			Updates(map[string]any{"removed": true, "digest": nil}).Error; err != nil {
			return err
		}
	}
	if err := g.record(tx, "revoke", ""); err != nil {
		return err
	}
	g.ParentID, g.Revoked = nil, true
	return g.advance(tx)
}

func oauthParentActive(t *Token) bool {
	return t.Kind == OAuthParent && t.Status == common.TokenStatusEnabled &&
		(t.ExpiredTime == -1 || t.ExpiredTime > time.Now().Unix()) && (t.UnlimitedQuota || t.RemainQuota > 0)
}

// Resolve only through a live delegation. The returned group is request-local.
func ResolveOAuthKey(raw string) (*Token, error) {
	if !oauthKeysEnabled() || len(raw) != 47 || !strings.HasPrefix(raw, "og1_") {
		return nil, ErrTokenInvalid
	}
	var row OAuthGroupKey
	var grant OAuthGrant
	var client OAuthClient
	var user User
	var parent Token
	db := dbx.DB
	if db.Where("digest = ? AND removed = ?", oauthDigest("group", raw), false).First(&row).Error != nil ||
		db.Where("parent_id = ? AND user_id = ? AND revoked = ?", row.ParentID, row.UserID, false).First(&grant).Error != nil ||
		db.Where("id = ?", grant.ClientID).First(&client).Error != nil || !client.Enabled || !client.AllowKeys ||
		db.First(&user, row.UserID).Error != nil || user.Status != common.UserStatusEnabled || !oauthGroupAllowed(user.Group, row.Name) ||
		db.Where("id = ? AND user_id = ?", row.ParentID, row.UserID).First(&parent).Error != nil || !oauthParentActive(&parent) {
		return nil, ErrTokenInvalid
	}
	parent.Group, parent.AutoGroups, parent.CrossGroupRetry = row.Name, "", false
	parent.OAuthGroupID, parent.OAuthClientID = row.ID, client.ID
	return &parent, nil
}

func OAuthModelAllowed(t *Token, name string) bool {
	return slices.Contains(groupModels([]string{t.Group}), name) && (!t.ModelLimitsEnabled || t.GetModelLimitsMap()[name])
}

func IsOAuthAccount(key string) bool { return strings.HasPrefix(key, oauthPrefix) }

// Group accounts never enter the delayed Redis/batch write path. A disabled
// or archived account can still settle a previously accepted request.
func OAuthQuotaDelta(id int, key string, delta int, reserve bool) (bool, error) {
	if delta < -math.MaxInt32 || delta > math.MaxInt32 || (reserve && delta > 0) {
		return false, ErrTokenInvalid
	}
	q := dbx.DB.Model(&Token{}).Where("id = ? AND "+dbx.KeyCol()+" = ? AND kind IN ?", id, key, []int{OAuthParent, oauthArchive})
	if reserve {
		q = q.Where("kind = ? AND status = ? AND (expired_time = -1 OR expired_time > ?) AND (unlimited_quota = ? OR remain_quota >= ?)",
			OAuthParent, common.TokenStatusEnabled, time.Now().Unix(), true, -delta)
	}
	if delta < 0 {
		q = q.Where("used_quota <= ? AND remain_quota >= ?", math.MaxInt32+delta, math.MinInt32-delta)
	} else {
		q = q.Where("remain_quota <= ? AND used_quota >= ?", math.MaxInt32-delta, math.MinInt32+delta)
	}
	res := q.Updates(map[string]any{
		"remain_quota": gorm.Expr("remain_quota + ?", delta),
		"used_quota": gorm.Expr("used_quota - ?", delta),
		"quota_version": gorm.Expr("quota_version + 1"),
		"accessed_time": time.Now().Unix(),
	})
	if res.Error == nil && !reserve && res.RowsAffected != 1 {
		return false, ErrTokenInvalid
	}
	return res.RowsAffected == 1, res.Error
}

func BillingToken(id int, key string) (*Token, error) {
	if IsOAuthAccount(key) {
		var t Token
		err := dbx.DB.Where("id = ? AND "+dbx.KeyCol()+" = ? AND kind IN ?", id, key, []int{OAuthParent, oauthArchive}).First(&t).Error
		return &t, err
	}
	return GetTokenByKey(key, false)
}

func insertOrdinaryToken(t *Token) error {
	return dbx.DB.Transaction(func(tx *gorm.DB) error {
		var u User
		if err := dbx.LockForUpdate(tx).Select("id").First(&u, t.UserId).Error; err != nil {
			return err
		}
		return insertLimitedToken(tx, t)
	})
}

func insertLimitedToken(tx *gorm.DB, t *Token) error {
	var count int64
	if err := tx.Model(&Token{}).Where("user_id = ? AND kind IN ?", t.UserId, []int{0, OAuthParent}).Count(&count).Error; err != nil {
		return err
	}
	if count >= int64(GetMaxUserTokens()) {
		return ErrTokenInvalid
	}
	return tx.Create(t).Error
}
