package identity

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/internal/authtoken"
	"github.com/QuantumNous/new-api/internal/common"
	"github.com/QuantumNous/new-api/internal/common/dbx"
	"github.com/QuantumNous/new-api/internal/transport/fiberadapter"
	"github.com/QuantumNous/new-api/internal/transport/contract"
	"github.com/QuantumNous/new-api/internal/transport/testutil"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestOAuth2LoginConsentAndCodeReplay(t *testing.T) {
	setupIdentityTestDB(t)
	t.Setenv("OAUTH2_ISSUER", "https://issuer.example")
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "signing.pem")
	require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0600))
	t.Setenv("OAUTH2_PRIVATE_KEY_FILE", path)
	user := User{Username: "login", AuthVersion: 1, Status: common.UserStatusEnabled}
	require.NoError(t, dbx.DB.Create(&user).Error)
	session := UserSession{SID: "web", UserID: user.Id, UserAuthVersion: 1, Status: UserSessionStatusActive, ExpiresAt: time.Now().Unix()+600}
	require.NoError(t, dbx.DB.Create(&session).Error)
	app := OAuthClient{ID: "client", Enabled: true, Version: 1, Callbacks: "https://app.example/cb", SecretHash: oauthDigest("client", "secret")}
	require.NoError(t, dbx.DB.Create(&app).Error)
	verifier := oauthRandom()
	h := sha256.Sum256([]byte(verifier))
	q := url.Values{"client_id": {app.ID}, "response_type": {"code"}, "scope": {"openid"}, "nonce": {"my-nonce"}, "state": {"original"},
		"code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(h[:])}}
	for _, decision := range []string{"invalid", "deny", "login"} {
		q.Set("redirect_uri", app.Callbacks)
		if decision == "invalid" {
			q.Set("redirect_uri", app.Callbacks+"/different")
		}
		c, rec := newAuthenticatedContext(t, "GET", "/api/oauth2/authorize?"+q.Encode(), nil, user.Id)
		OAuthAuthorize(c)
		if decision == "invalid" {
			assert.Equal(t, 400, rec.Code)
			assert.Empty(t, rec.Header().Get("Location"))
			continue
		}
		require.Equal(t, 302, rec.Code)
		next, err := url.Parse(rec.Header().Get("Location"))
		require.NoError(t, err)
		request := next.Query().Get("request")
		id := authtoken.AuthIdentity{UserID: user.Id, SessionID: session.SID, SessionVersion: 1, UserAuthVersion: 1}
		c, rec = newAuthenticatedContext(t, "POST", "/api/oauth2/consent/preview", common.H{"request": request}, user.Id)
		c.Set(authtoken.AuthIdentityContextKey, id)
		OAuthPreview(c)
		var preview struct{ Data struct{ Ticket string } }
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &preview))
		require.NotEmpty(t, preview.Data.Ticket)
		c, rec = newAuthenticatedContext(t, "POST", "/api/oauth2/consent", common.H{"request": request, "ticket": preview.Data.Ticket, "decision": decision}, user.Id)
		c.Set(authtoken.AuthIdentityContextKey, id)
		OAuthConsent(c)
		var consent struct{ Data struct{ Redirect string } }
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &consent))
		cb, err := url.Parse(consent.Data.Redirect)
		require.NoError(t, err)
		require.Equal(t, "original", cb.Query().Get("state"))
		if decision == "deny" {
			assert.Empty(t, cb.Query().Get("code"))
			assert.Equal(t, "access_denied", cb.Query().Get("error"))
			continue
		}
		form := url.Values{"grant_type": {"authorization_code"}, "code": {cb.Query().Get("code")}, "redirect_uri": {app.Callbacks}}
		for i, value := range []string{oauthRandom(), verifier, verifier} {
			form.Set("code_verifier", value)
			req := httptest.NewRequest("POST", "/api/oauth2/token", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.SetBasicAuth(app.ID, "secret")
			c, rec = fiberadapter.NewSyntheticContext(req)
			OAuthExchange(c)
			if i != 1 {
				assert.Equal(t, 400, rec.Code)
				continue
			}
			require.Equal(t, 200, rec.Code)
			var out map[string]any
			require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &out))
			signed, ok := out["id_token"].(string)
			require.True(t, ok)
			parsed, err := jwt.Parse(signed, func(_ *jwt.Token) (any, error) { return &key.PublicKey, nil },
				jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(oauthIssuer()), jwt.WithAudience(app.ID))
			require.NoError(t, err)
			assert.Equal(t, "my-nonce", parsed.Claims.(jwt.MapClaims)["nonce"])
			assert.Equal(t, "openid", out["scope"])
			c, rec = newAuthenticatedContext(t, "GET", "/api/oauth2/userinfo", nil, 0)
			c.Headers().Set("Authorization", "Bearer "+out["access_token"].(string))
			OAuthResource(c)
			assert.Contains(t, rec.Body.String(), parsed.Claims.(jwt.MapClaims)["sub"])
		}
	}
	var count int64
	require.NoError(t, dbx.DB.Model(&Token{}).Count(&count).Error)
	assert.Zero(t, count)
	require.NoError(t, dbx.DB.Model(&OAuthAccess{}).Count(&count).Error)
	assert.Zero(t, count)
}

func TestOAuth2SharedQuotaAndIsolation(t *testing.T) {
	setupIdentityTestDB(t)
	if dialect := os.Getenv("OAUTH_TEST_DIALECT"); dialect != "" {
		db, _ := openTokenControllerExternalDB(t, dialect, os.Getenv("OAUTH_TEST_DSN"))
		dbx.InitColumns()
		require.NoError(t, db.AutoMigrate(&User{}, &Token{}, &OAuthClient{}, &OAuthGrant{}, &OAuthGroupKey{}, &OAuthAccess{}, &OAuthEvent{}))
	}
	t.Setenv("SESSION_SECRET", common.SessionSecret)
	t.Setenv("OAUTH2_ISSUER", "https://issuer.example")
	t.Setenv("OAUTH2_ENABLED", "1")
	t.Setenv("OAUTH2_GROUP_KEYS", "1")
	old := OnIsUserSelectableGroup
	OnIsUserSelectableGroup = func(_, group string) bool { return group == "default" || group == "vip" }
	t.Cleanup(func() { OnIsUserSelectableGroup = old })
	user := User{Username: "owner", Status: common.UserStatusEnabled}
	require.NoError(t, dbx.DB.Create(&user).Error)
	parent := Token{Kind: OAuthParent, UserId: user.Id, Key: oauthPrefix+oauthRandom(), RemainQuota: 100, Status: common.TokenStatusEnabled, ExpiredTime: -1}
	require.NoError(t, dbx.DB.Create(&parent).Error)
	app := OAuthClient{ID: "a", Enabled: true, Version: 1, AllowKeys: true, SecretHash: oauthDigest("client", "secret")}
	require.NoError(t, dbx.DB.Create(&app).Error)
	g := OAuthGrant{ClientID: app.ID, UserID: user.Id, Version: 1, ParentID: &parent.Id, Subject: oauthRandom()}
	require.NoError(t, dbx.DB.Create(&g).Error)
	require.NoError(t, dbx.DB.Transaction(func(tx *gorm.DB) error { return g.setGroups(tx, user.Group, []string{"default", "vip"}) }))
	access := OAuthAccess{Digest: oauthDigest("access", "oa1_test"), GrantID: g.ID, UserID: user.Id, ClientID: app.ID, ClientVersion: 1, Version: 1, Keys: true, Expires: time.Now().Unix()+300}
	require.NoError(t, dbx.DB.Create(&access).Error)
	var wg sync.WaitGroup
	recorders := make([]*httptest.ResponseRecorder, 2)
	for i := range recorders {
		c, rec := newAuthenticatedContext(t, "POST", "/api/oauth2/group-keys", common.H{"access_token": "oa1_test", "groups": []string{"default", "vip", "auto", "vip"}}, 0)
		c.HTTPRequest().SetBasicAuth("a", "secret")
		recorders[i] = rec
		wg.Add(1)
		go func() {
			defer wg.Done()
			OAuthResource(c)
		}()
	}
	wg.Wait()
	issued := map[string]string{}
	for _, rec := range recorders {
		require.Equal(t, 200, rec.Code)
		var out struct{ Results []struct{ Group, Status, Key string } }
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &out))
		require.Len(t, out.Results, 3)
		for _, item := range out.Results {
			if item.Status == "issued" {
				assert.Empty(t, issued[item.Group])
				issued[item.Group] = strings.TrimPrefix(item.Key, "sk-")
			} else {
				assert.Empty(t, item.Key)
			}
		}
	}
	require.Len(t, issued, 2)
	other := OAuthClient{ID: "b", Enabled: true, Version: 1, AllowKeys: true, SecretHash: oauthDigest("client", "second")}
	require.NoError(t, dbx.DB.Create(&other).Error)
	wrong, wrongResponse := newAuthenticatedContext(t, "POST", "/api/oauth2/group-keys", common.H{"access_token": "oa1_test", "groups": []string{"default"}}, 0)
	wrong.HTTPRequest().SetBasicAuth("b", "second")
	OAuthResource(wrong)
	assert.Equal(t, 401, wrongResponse.Code)
	require.NoError(t, dbx.DB.Model(&app).Update("enabled", false).Error)
	_, blocked := ResolveOAuthKey(issued["default"])
	require.Error(t, blocked)
	require.NoError(t, dbx.DB.Model(&app).Update("enabled", true).Error)
	management, output := newAuthenticatedContext(t, "GET", "/api/token/?view=management", nil, user.Id)
	management.Set(authtoken.AuthIdentityContextKey, authtoken.AuthIdentity{UserID: user.Id, SessionID: "test", SessionVersion: 1, UserAuthVersion: 1})
	GetAllTokens(management)
	var page struct { Data struct { Items []map[string]any } }
	require.NoError(t, common.Unmarshal(output.Body.Bytes(), &page))
	require.Len(t, page.Data.Items, 1)
	assert.NotContains(t, page.Data.Items[0], "key")
	assert.NotContains(t, output.Body.String(), parent.Key)
	assert.NotContains(t, output.Body.String(), issued["default"])
	assert.NotContains(t, output.Body.String(), issued["vip"])
	ordinary := Token{UserId: user.Id, Key: "manual"}
	require.NoError(t, dbx.DB.Create(&ordinary).Error)
	_, err := GetTokenByIds(parent.Id, user.Id)
	assert.Error(t, err)
	_, err = GetTokenByKey(parent.Key, false)
	assert.Error(t, err)
	_, err = GetTokenKeysByIds([]int{ordinary.Id, parent.Id}, user.Id)
	assert.Error(t, err)
	_, err = BatchDeleteTokens([]int{ordinary.Id, parent.Id}, user.Id)
	assert.Error(t, err)
	rows, err := GetAllUserTokens(user.Id, 0, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, ordinary.Id, rows[0].Id)
	for group, amount := range map[string]int{"default": 12, "vip": 18} {
		token, err := ResolveOAuthKey(issued[group])
		require.NoError(t, err)
		assert.Equal(t, group, token.Group)
		assert.Equal(t, parent.Id, token.Id)
		reserved, err := OAuthQuotaDelta(token.Id, token.Key, -amount, true)
		require.NoError(t, err)
		require.True(t, reserved)
	}
	view, err := g.view(dbx.DB)
	require.NoError(t, err)
	assert.NotContains(t, view, "key")
	assert.Equal(t, float64(70)/common.QuotaPerUnit, view["remain_quota_display"])
	assert.Equal(t, float64(30)/common.QuotaPerUnit, view["used_quota_display"])
	require.NoError(t, dbx.DB.Transaction(func(tx *gorm.DB) error {
		if err := g.advance(tx); err != nil {
			return err
		}
		return g.setGroups(tx, user.Group, []string{"default"})
	}))
	_, err = ResolveOAuthKey(issued["vip"])
	assert.Error(t, err)
	_, err = ResolveOAuthKey(issued["default"])
	require.NoError(t, err)
	require.NoError(t, dbx.DB.Transaction(func(tx *gorm.DB) error {
		return g.setGroups(tx, user.Group, []string{"default", "vip"})
	}))
	_, err = ResolveOAuthKey(issued["vip"])
	assert.Error(t, err)
	var restored OAuthGroupKey
	require.NoError(t, dbx.DB.Where("parent_id = ? AND name = ?", parent.Id, "vip").First(&restored).Error)
	assert.False(t, restored.Removed)
	assert.Nil(t, restored.Digest)
	require.NoError(t, dbx.DB.Transaction(g.revoke))
	_, err = ResolveOAuthKey(issued["default"])
	assert.Error(t, err)
	require.NoError(t, IncreaseTokenQuota(parent.Id, parent.Key, 18))
	archived, err := GetTokenById(parent.Id)
	require.NoError(t, err)
	assert.Equal(t, 88, archived.RemainQuota)
}

func TestOAuth2ConcurrentReserve(t *testing.T) {
	setupIdentityTestDB(t)
	useUserCacheMiniRedis(t)
	common.RedisEnabled, common.BatchUpdateEnabled = true, true
	account := Token{Kind: OAuthParent, Key: oauthPrefix+oauthRandom(), RemainQuota: 10, ExpiredTime: -1, Status: common.TokenStatusEnabled}
	require.NoError(t, dbx.DB.Create(&account).Error)
	out := make(chan bool, 2)
	for range 2 {
		go func() {
			ok, err := OAuthQuotaDelta(account.Id, account.Key, -8, true)
			assert.NoError(t, err)
			out <- ok
		}()
	}
	assert.NotEqual(t, <-out, <-out)
	require.NoError(t, IncreaseTokenQuota(account.Id, account.Key, 8))
	row, err := GetTokenById(account.Id)
	require.NoError(t, err)
	assert.Equal(t, 10, row.RemainQuota)
	assert.Zero(t, row.UsedQuota)
}

func TestOAuth2PolicyDoesNotResetConsumption(t *testing.T) {
	setupIdentityTestDB(t)
	u := User{Username: "policy-owner", AffCode: "policy-owner"}
	require.NoError(t, dbx.DB.Create(&u).Error)
	token := Token{Kind: OAuthParent, UserId: u.Id, Key: oauthPrefix+oauthRandom(), RemainQuota: 100, QuotaVersion: 1, Status: common.TokenStatusEnabled, ExpiredTime: -1}
	require.NoError(t, dbx.DB.Create(&token).Error)
	g := OAuthGrant{ClientID: "client", Subject: oauthRandom(), UserID: u.Id, Version: 1, ParentID: &token.Id}
	require.NoError(t, dbx.DB.Create(&g).Error)
	require.NoError(t, DecreaseTokenQuota(token.Id, token.Key, 30))
	path := "/api/user/oauth-grants/" + strconv.Itoa(g.ID)
	patch := func(uid int, version int64, policy common.H) int {
		body, err := common.Marshal(common.H{"version": version, "policy": policy})
		require.NoError(t, err)
		req := httptest.NewRequest("PATCH", path, strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://issuer.example")
		res := testutil.ServeBufferedRoute(t, "PATCH", "/api/user/oauth-grants/:id", []contract.Middleware{func(c contract.Context) {
			c.Set("id", uid)
			c.Set(authtoken.AuthIdentityContextKey, authtoken.AuthIdentity{UserID: uid, SessionID: "test", SessionVersion: 1, UserAuthVersion: 1})
			c.Next()
		}, OAuthBrowserGuard}, OAuthGrants, req)
		defer res.Body.Close()
		return res.StatusCode
	}
	t.Setenv("OAUTH2_ISSUER", "https://issuer.example")
	other := User{Username: "another-owner", AffCode: "another-owner"}
	require.NoError(t, dbx.DB.Create(&other).Error)
	assert.Equal(t, 404, patch(other.Id, 1, common.H{"enabled": false}))
	assert.Equal(t, 200, patch(u.Id, 1, common.H{"groups": []string{}, "models": []string{"a"}, "model_limits_enabled": true}))
	assert.Equal(t, 409, patch(u.Id, 1, common.H{"enabled": false}))
	assert.Equal(t, 409, patch(u.Id, 2, common.H{"quota_version": 1, "remain_quota_display": 100}))
	saved, err := GetTokenById(token.Id)
	require.NoError(t, err)
	assert.Equal(t, 70, saved.RemainQuota)
	assert.Equal(t, 30, saved.UsedQuota)
	assert.Equal(t, "a", saved.ModelLimits)
	assert.Equal(t, int64(2), saved.QuotaVersion)
}

func TestOAuth2GroupModelIntersection(t *testing.T) {
	old := resolveGroupModels
	t.Cleanup(func() { resolveGroupModels = old })
	resolveGroupModels = func(groups []string) []string {
		if groups[0] == "default" {
			return []string{"general", "shared"}
		}
		return []string{"special", "shared"}
	}
	token := Token{Group: "default", ModelLimitsEnabled: true, ModelLimits: "general,special"}
	assert.True(t, OAuthModelAllowed(&token, "general"))
	assert.False(t, OAuthModelAllowed(&token, "special"))
	assert.False(t, OAuthModelAllowed(&token, "shared"))
	token.Group = "vip"
	assert.True(t, OAuthModelAllowed(&token, "special"))
	assert.False(t, OAuthModelAllowed(&token, "general"))
	token.ModelLimits = ""
	assert.False(t, OAuthModelAllowed(&token, "special"))
}
