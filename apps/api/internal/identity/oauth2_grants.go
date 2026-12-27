package identity

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/internal/authtoken"
	"github.com/QuantumNous/new-api/internal/common"
	"github.com/QuantumNous/new-api/internal/common/dbx"
	"github.com/QuantumNous/new-api/internal/transport/contract"
	"gorm.io/gorm"
)

func oauthOptions(group string) map[string][]string {
	options := map[string][]string{}
	for name := range userUsableGroups(group) {
		if oauthGroupAllowed(group, name) {
			options[name] = append([]string{}, groupModels([]string{name})...)
		}
	}
	return options
}

func (g OAuthGrant) view(tx *gorm.DB) (common.H, error) {
	var t Token
	if g.ParentID == nil || tx.Where("user_id = ? AND kind = ?", g.UserID, OAuthParent).First(&t, *g.ParentID).Error != nil {
		return nil, ErrAuthFlowInvalid
	}
	var rows []OAuthGroupKey
	if err := tx.Where("parent_id = ? AND removed = ?", t.Id, false).Order("name").Find(&rows).Error; err != nil {
		return nil, err
	}
	return oauthSummary(t, g, rows), nil
}

func oauthSummary(t Token, g OAuthGrant, rows []OAuthGroupKey) common.H {
	groups, pending := []string{}, []string{}
	for _, row := range rows {
		groups = append(groups, row.Name)
		if row.Digest == nil {
			pending = append(pending, row.Name)
		}
	}
	return common.H{
		"kind": "oauth", "id": t.Id, "name": t.Name, "grant_id": g.ID, "client_id": g.ClientID, "version": g.Version,
		"status": t.Status, "groups": groups, "pending": pending, "models": t.GetModelLimits(),
		"model_limits_enabled": t.ModelLimitsEnabled, "allow_ips": t.AllowIps, "setting": t.Setting,
		"expired_time": t.ExpiredTime, "created_time": t.CreatedTime, "unlimited_quota": t.UnlimitedQuota,
		"quota_version": t.QuotaVersion, "remain_quota_display": t.RemainQuotaDisplay, "used_quota_display": t.UsedQuotaDisplay,
	}
}

func oauthManagementList(c contract.Context) {
	id, ok := authtoken.ReadSessionAuthIdentity(c)
	if !ok || id.UserID != c.GetInt("id") {
		oauthFail(c, 403, "access_denied")
		return
	}
	uid := id.UserID
	page := common.GetPageQuery(c)
	rows, total, err := searchTokens(uid, c.Query("keyword"), c.Query("token"), page.GetStartIdx(), page.GetPageSize(), true)
	if err != nil {
		oauthFail(c, 400, "invalid_request")
		return
	}
	var ids []int
	for _, t := range rows {
		if t.Kind == OAuthParent {
			ids = append(ids, t.Id)
		}
	}
	grants := map[int]OAuthGrant{}
	keys := map[int][]OAuthGroupKey{}
	if len(ids) > 0 {
		var gs []OAuthGrant
		var ks []OAuthGroupKey
		if dbx.DB.Where("user_id = ? AND parent_id IN ? AND revoked = ?", uid, ids, false).Find(&gs).Error != nil ||
			dbx.DB.Where("user_id = ? AND parent_id IN ? AND removed = ?", uid, ids, false).Order("name").Find(&ks).Error != nil {
			oauthFail(c, 500, "server_error")
			return
		}
		for _, g := range gs {
			grants[*g.ParentID] = g
		}
		for _, k := range ks {
			keys[k.ParentID] = append(keys[k.ParentID], k)
		}
	}
	items := []any{}
	for _, t := range rows {
		if t.Kind == 0 {
			items = append(items, buildMaskedTokenResponse(t))
		} else if g, ok := grants[t.Id]; ok {
			items = append(items, oauthSummary(*t, g, keys[t.Id]))
		}
	}
	page.SetTotal(int(total))
	page.SetItems(items)
	common.CtxApiSuccess(c, page)
}

func OAuthGrants(c contract.Context) {
	uid := c.GetInt("id")
	if c.Param("id") == "" {
		var rows []OAuthGrant
		if dbx.DB.Where("user_id = ? AND revoked = ?", uid, false).Find(&rows).Error != nil {
			oauthFail(c, 500, "server_error")
			return
		}
		items := []common.H{}
		for _, g := range rows {
			var app OAuthClient
			if dbx.DB.Where("id = ?", g.ClientID).First(&app).Error != nil {
				oauthFail(c, 500, "server_error")
				return
			}
			items = append(items, common.H{"name": app.Name, "client_id": app.ID, "grant_id": g.ID, "version": g.Version, "keys": g.ParentID != nil})
		}
		common.CtxApiSuccess(c, items)
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		oauthFail(c, 404, "not_found")
		return
	}
	var in struct {
		Version int64
		Group string
		Policy oauthPolicy
	}
	if c.Method() != "GET" && c.BindJSON(&in) != nil {
		oauthFail(c, 400, "invalid_request")
		return
	}
	var view common.H
	var group string
	err = dbx.DB.Transaction(func(tx *gorm.DB) error {
		var g OAuthGrant
		var u User
		if dbx.LockForUpdate(tx).First(&u, uid).Error != nil || u.Status != common.UserStatusEnabled ||
			dbx.LockForUpdate(tx).Where("user_id = ? AND revoked = ?", uid, false).First(&g, id).Error != nil {
			return gorm.ErrRecordNotFound
		}
		if c.Method() == "GET" {
			group = u.Group
			var readErr error
			view, readErr = g.view(tx)
			return readErr
		}
		if in.Version != g.Version {
			return errGrantConflict
		}
		if strings.HasSuffix(strings.TrimRight(strings.ToLower(c.Path()), "/"), "/revoke") {
			return g.revoke(tx)
		}
		var t Token
		if g.ParentID == nil || dbx.LockForUpdate(tx).Where("user_id = ? AND kind = ?", uid, OAuthParent).First(&t, *g.ParentID).Error != nil {
			return ErrAuthFlowInvalid
		}
		if err := g.advance(tx); err != nil {
			return err
		}
		if c.Method() == "POST" {
			result := tx.Model(&OAuthGroupKey{}).Where("parent_id = ? AND fingerprint = ? AND removed = ? AND digest IS NOT NULL", t.Id, oauthHash(in.Group), false).
				Updates(map[string]any{"digest": nil, "issued_at": 0, "generation": gorm.Expr("generation + 1")})
			if result.Error != nil || result.RowsAffected != 1 {
				return errGrantConflict
			}
			return g.record(tx, "reissue", in.Group)
		}
		p := in.Policy
		if err := p.apply(&t, false); err != nil {
			return err
		}
		if p.Groups != nil {
			if err := g.setGroups(tx, u.Group, *p.Groups); err != nil {
				return err
			}
		}
		fields := []string{"status", "expired_time", "model_limits_enabled", "model_limits", "allow_ips", "setting"}
		if p.Amount != nil || p.Unlimited != nil {
			fields = append(fields, "remain_quota", "unlimited_quota", "quota_version")
		}
		if err := tx.Model(&t).Select(fields).Updates(&t).Error; err != nil {
			return err
		}
		return g.record(tx, "edit", "")
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		oauthFail(c, 404, "not_found")
	} else if errors.Is(err, errGrantConflict) {
		oauthFail(c, 409, "conflict")
	} else if err != nil {
		oauthFail(c, 400, "invalid_request")
	} else {
		if view != nil {
			view["options"] = oauthOptions(group)
		}
		common.CtxApiSuccess(c, view)
	}
}

// Application endpoints use Basic plus an opaque access token in the POST
// body. The userinfo endpoint uses the standard Bearer scheme.
func OAuthResource(c contract.Context) {
	var in struct {
		Access string `json:"access_token"`
		Groups []string `json:"groups"`
	}
	var authenticated *OAuthClient
	if c.Method() == "GET" {
		header := c.Header("Authorization")
		if strings.HasPrefix(header, "Bearer ") {
			in.Access = strings.TrimPrefix(header, "Bearer ")
		}
	} else {
		var ok bool
		authenticated, ok = oauthClientAuth(c)
		if !ok {
			return
		}
		if c.ContentType() != "application/json" || c.RawQuery() != "" || c.BindJSON(&in) != nil || len(in.Groups) > 256 {
			oauthFail(c, 400, "invalid_request")
			return
		}
	}
	if !strings.HasPrefix(in.Access, "oa1_") {
		oauthFail(c, 401, "invalid_token")
		return
	}
	var payload common.H
	err := dbx.DB.Transaction(func(tx *gorm.DB) error {
		var a OAuthAccess
		var app OAuthClient
		var g OAuthGrant
		var user User
		if tx.Where("digest = ? AND expires > ?", oauthDigest("access", in.Access), time.Now().Unix()).First(&a).Error != nil ||
			(authenticated != nil && authenticated.ID != a.ClientID) ||
			dbx.LockForUpdate(tx).Where("id = ?", a.ClientID).First(&app).Error != nil || !app.Enabled || app.Version != a.ClientVersion ||
			dbx.LockForUpdate(tx).First(&user, a.UserID).Error != nil || user.Status != common.UserStatusEnabled ||
			dbx.LockForUpdate(tx).First(&g, a.GrantID).Error != nil || g.Revoked || g.Version != a.Version || g.UserID != a.UserID || g.ClientID != a.ClientID ||
			dbx.LockForUpdate(tx).Where("digest = ? AND expires > ?", a.Digest, time.Now().Unix()).First(&a).Error != nil {
			return ErrAuthFlowInvalid
		}
		if c.Method() == "GET" {
			payload = common.H{"sub": g.Subject}
			return nil
		}
		if strings.HasSuffix(strings.TrimRight(strings.ToLower(c.Path()), "/"), "/disconnect") {
			payload = common.H{"disconnected": true}
			return g.revoke(tx)
		}
		var parent Token
		if !oauthKeysEnabled() || !app.AllowKeys || !a.Keys || g.ParentID == nil || len(in.Groups) == 0 ||
			dbx.LockForUpdate(tx).First(&parent, *g.ParentID).Error != nil || parent.UserId != g.UserID || !oauthParentActive(&parent) {
			return ErrTokenInvalid
		}
		results := []common.H{}
		slices.Sort(in.Groups)
		for _, name := range slices.Compact(in.Groups) {
			var row OAuthGroupKey
			item := common.H{"group": name, "status": "unavailable"}
			results = append(results, item)
			if !oauthGroupAllowed(user.Group, name) {
				continue
			}
			found := dbx.LockForUpdate(tx).Where("parent_id = ? AND fingerprint = ? AND removed = ?", parent.Id, oauthHash(name), false).Limit(1).Find(&row)
			if found.Error != nil {
				return found.Error
			}
			if row.ID == 0 || row.Name != name {
				continue
			}
			if row.Digest != nil {
				item["status"] = "existing"
				continue
			}
			raw := "og1_"+oauthRandom()
			res := tx.Model(&OAuthGroupKey{}).Where("id = ? AND generation = ? AND removed = ? AND digest IS NULL", row.ID, row.Generation, false).
				Updates(map[string]any{"digest": oauthDigest("group", raw), "issued_at": time.Now().Unix()})
			if res.Error != nil || res.RowsAffected != 1 {
				return errGrantConflict
			}
			if err := g.record(tx, "issue", name); err != nil {
				return err
			}
			item["status"], item["key"] = "issued", "sk-"+raw
		}
		payload = common.H{"grant_version": g.Version, "results": results}
		return nil
	})
	if err == ErrAuthFlowInvalid {
		c.SetHeader("WWW-Authenticate", "Bearer")
		oauthFail(c, 401, "invalid_token")
	} else if err == ErrTokenInvalid {
		oauthFail(c, 403, "insufficient_scope")
	} else if err != nil {
		oauthFail(c, 409, "conflict")
	} else {
		_ = c.JSON(200, payload)
	}
}
