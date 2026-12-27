package identity

import (
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"math/big"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/internal/authtoken"
	"github.com/QuantumNous/new-api/internal/common"
	"github.com/QuantumNous/new-api/internal/common/dbx"
	"github.com/QuantumNous/new-api/internal/transport/contract"
	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"
)

const (
	requestPurpose = "oauth2_request"
	approvalPurpose = "oauth2_approval"
	codePurpose = "oauth2_code"
)

var verifierPattern = regexp.MustCompile("^[A-Za-z0-9._~-]{43,128}$")

func oauthIssuer() string {
	issuer := os.Getenv("OAUTH2_ISSUER")
	u, err := url.Parse(issuer)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || issuer != "https://"+u.Host {
		return ""
	}
	return issuer
}

func oauthSigner() (*rsa.PrivateKey, error) {
	pem, err := os.ReadFile(os.Getenv("OAUTH2_PRIVATE_KEY_FILE"))
	if err != nil {
		return nil, err
	}
	key, err := jwt.ParseRSAPrivateKeyFromPEM(pem)
	if err != nil || key.N.BitLen() < 2048 {
		return nil, ErrAuthFlowInvalid
	}
	return key, nil
}

func oauthJWK(key *rsa.PublicKey) common.H {
	n := base64.RawURLEncoding.EncodeToString(key.N.Bytes())
	e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())
	return common.H{"kty": "RSA", "use": "sig", "alg": "RS256", "n": n, "e": e, "kid": oauthHash(n+"."+e)}
}

func oauthFail(c contract.Context, status int, code string) {
	c.AbortWithStatusJSON(status, common.H{"error": code, "success": false, "message": code})
}

func OAuthProviderGuard(c contract.Context) {
	c.SetHeader("Cache-Control", "no-store")
	c.SetHeader("Referrer-Policy", "no-referrer")
	c.SetHeader("X-Content-Type-Options", "nosniff")
	if os.Getenv("OAUTH2_ENABLED") != "1" || oauthIssuer() == "" || os.Getenv("SESSION_SECRET") == "" {
		oauthFail(c, 404, "disabled")
		return
	}
	if c.ContentLength() > 65536 || len(c.RawQuery()) > 8192 {
		oauthFail(c, 413, "invalid_request")
		return
	}
	c.Next()
}

func OAuthBrowserGuard(c contract.Context) {
	_, ok := authtoken.ReadSessionAuthIdentity(c)
	if !ok || (c.Method() != "GET" && (c.Header("Origin") != oauthIssuer() || c.ContentType() != "application/json")) {
		oauthFail(c, 403, "access_denied")
		return
	}
	c.Next()
}

func OAuthDiscovery(c contract.Context) {
	base := oauthIssuer()+"/api/oauth2/"
	scopes := []string{"openid"}
	if oauthKeysEnabled() {
		scopes = append(scopes, "keys:issue")
	}
	_ = c.JSON(200, common.H{
		"issuer": oauthIssuer(), "authorization_endpoint": base+"authorize", "token_endpoint": base+"token",
		"userinfo_endpoint": base+"userinfo", "revocation_endpoint": base+"revoke", "jwks_uri": base+"jwks",
		"response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code"},
		"subject_types_supported": []string{"pairwise"}, "id_token_signing_alg_values_supported": []string{"RS256"},
		"token_endpoint_auth_methods_supported": []string{"client_secret_basic"},
		"code_challenge_methods_supported": []string{"S256"}, "scopes_supported": scopes,
	})
}

func OAuthJWKS(c contract.Context) {
	key, err := oauthSigner()
	if err != nil {
		oauthFail(c, 503, "temporarily_unavailable")
		return
	}
	keys := []common.H{oauthJWK(&key.PublicKey)}
	if path := os.Getenv("OAUTH2_PREVIOUS_PUBLIC_KEY_FILE"); path != "" {
		pem, err := os.ReadFile(path)
		pub, parseErr := jwt.ParseRSAPublicKeyFromPEM(pem)
		if err != nil || parseErr != nil || pub.N.BitLen() < 2048 {
			oauthFail(c, 503, "temporarily_unavailable")
			return
		}
		keys = append(keys, oauthJWK(pub))
	}
	_ = c.JSON(200, common.H{"keys": keys})
}

func OAuthClients(c contract.Context) {
	if c.Method() == "GET" {
		clients := []OAuthClient{}
		if dbx.DB.Order("name").Find(&clients).Error != nil {
			oauthFail(c, 500, "server_error")
			return
		}
		common.CtxApiSuccess(c, clients)
		return
	}
	var in OAuthClient
	if c.BindJSON(&in) != nil || strings.TrimSpace(in.Name) == "" || len(in.Name) > 100 || len(in.Callbacks) > 4096 {
		oauthFail(c, 400, "invalid_request")
		return
	}
	var callbacks []string
	for _, raw := range strings.Split(in.Callbacks, "\n") {
		raw = strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "#?*\\ \r\t") {
			oauthFail(c, 400, "invalid_redirect_uri")
			return
		}
		callbacks = append(callbacks, raw)
	}
	if len(callbacks) == 0 {
		oauthFail(c, 400, "invalid_redirect_uri")
		return
	}
	in.Callbacks = strings.Join(callbacks, "\n")
	if c.Method() == "POST" {
		secret := oauthRandom()
		in.ID, in.Version, in.SecretHash = oauthHash(oauthRandom()), 1, oauthDigest("client", secret)
		if dbx.DB.Create(&in).Error != nil {
			oauthFail(c, 500, "server_error")
			return
		}
		common.CtxApiSuccess(c, common.H{"client_id": in.ID, "client_secret": secret})
		return
	}
	err := dbx.DB.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&OAuthClient{}).Where("id = ? AND version = ?", c.Param("id"), in.Version).
			Updates(map[string]any{"name": in.Name, "callbacks": in.Callbacks, "allow_keys": in.AllowKeys, "enabled": in.Enabled, "version": in.Version+1})
		if result.Error != nil || result.RowsAffected != 1 {
			return errGrantConflict
		}
		ids := tx.Model(&OAuthGrant{}).Select("parent_id").Where("client_id = ? AND revoked = ?", c.Param("id"), false)
		return tx.Model(&Token{}).Where("kind = ? AND id IN (?)", OAuthParent, ids).Update("name", in.Name).Error
	})
	if err != nil {
		oauthFail(c, 409, "conflict")
		return
	}
	common.CtxApiSuccess(c, nil)
}

type oauthRequest struct {
	Client, Callback, Nonce, State, Challenge string
	ClientVersion, GrantVersion int64
	Keys bool
	RequestHash string
}

func oauthSingle(v url.Values) bool {
	for _, values := range v {
		if len(values) != 1 {
			return false
		}
	}
	return true
}

func oauthFlow(tx *gorm.DB, purpose string, r oauthRequest, id authtoken.AuthIdentity, ttl time.Duration) (string, error) {
	data, err := common.Marshal(r)
	if err != nil {
		return "", err
	}
	value, _, err := createAuthFlowTx(tx, AuthFlowCreate{Purpose: purpose, Provider: r.Client, UserId: id.UserID,
		SessionId: id.SessionID, Payload: string(data), ExpiresAt: time.Now().Add(ttl)})
	return value, err
}

func OAuthAuthorize(c contract.Context) {
	q, err := url.ParseQuery(c.RawQuery())
	var app OAuthClient
	if err != nil || !oauthSingle(q) || dbx.DB.Where("id = ?", q.Get("client_id")).First(&app).Error != nil ||
		app.ID != q.Get("client_id") || !app.Enabled || !slices.Contains(strings.Split(app.Callbacks, "\n"), q.Get("redirect_uri")) {
		oauthFail(c, 400, "invalid_request")
		return
	}
	scope := q.Get("scope")
	r := oauthRequest{Client: app.ID, ClientVersion: app.Version, Callback: q.Get("redirect_uri"), Nonce: q.Get("nonce"),
		State: q.Get("state"), Challenge: q.Get("code_challenge"), Keys: scope != "openid"}
	challenge, err := base64.RawURLEncoding.Strict().DecodeString(r.Challenge)
	if q.Get("response_type") != "code" || r.State == "" || r.Nonce == "" || q.Get("code_challenge_method") != "S256" ||
		err != nil || len(challenge) != 32 || len(r.Challenge) != 43 ||
		(q.Get("prompt") != "" && q.Get("prompt") != "consent") || q.Has("max_age") ||
		(q.Has("response_mode") && q.Get("response_mode") != "query") || q.Has("request_uri") || q.Has("request") ||
		(r.Keys && (!app.AllowKeys || !oauthKeysEnabled() || (scope != "openid keys:issue" && scope != "keys:issue openid"))) {
		oauthFail(c, 400, "invalid_request")
		return
	}
	if _, err := oauthSigner(); err != nil {
		oauthFail(c, 503, "temporarily_unavailable")
		return
	}
	id, err := oauthFlow(dbx.DB, requestPurpose, r, authtoken.AuthIdentity{}, 10*time.Minute)
	if err != nil {
		oauthFail(c, 500, "server_error")
		return
	}
	c.Redirect(302, oauthIssuer()+"/oauth-consent?request="+id)
}

func (r oauthRequest) app(tx *gorm.DB) (*OAuthClient, error) {
	var app OAuthClient
	if dbx.LockForUpdate(tx).Where("id = ?", r.Client).First(&app).Error != nil || !app.Enabled ||
		app.Version != r.ClientVersion || (r.Keys && (!app.AllowKeys || !oauthKeysEnabled())) ||
		!slices.Contains(strings.Split(app.Callbacks, "\n"), r.Callback) {
		return nil, ErrAuthFlowInvalid
	}
	return &app, nil
}

func oauthSession(tx *gorm.DB, uid int, sid string) (*User, error) {
	var user User
	var session UserSession
	if dbx.LockForUpdate(tx).First(&user, uid).Error != nil || user.Status != common.UserStatusEnabled ||
		tx.Where("sid = ? AND user_id = ? AND status = ? AND expires_at > ? AND user_auth_version = ?",
			sid, uid, UserSessionStatusActive, time.Now().Unix(), user.AuthVersion).First(&session).Error != nil {
		return nil, ErrAuthFlowInvalid
	}
	return &user, nil
}

func OAuthPreview(c contract.Context) {
	id, _ := authtoken.ReadSessionAuthIdentity(c)
	var in struct { Request string }
	var r oauthRequest
	if c.BindJSON(&in) != nil {
		oauthFail(c, 400, "invalid_request")
		return
	}
	flow, err := GetAuthFlow(in.Request, AuthFlowMatch{Purpose: requestPurpose})
	if err != nil || common.UnmarshalJsonStr(flow.Payload, &r) != nil {
		oauthFail(c, 400, "invalid_request")
		return
	}
	app, err := r.app(dbx.DB)
	user, sessionErr := oauthSession(dbx.DB, id.UserID, id.SessionID)
	if err != nil || sessionErr != nil {
		oauthFail(c, 403, "access_denied")
		return
	}
	var grant OAuthGrant
	result := dbx.DB.Where("client_id = ? AND user_id = ?", r.Client, id.UserID).Limit(1).Find(&grant)
	if result.Error != nil {
		oauthFail(c, 500, "server_error")
		return
	}
	r.GrantVersion, r.RequestHash = grant.Version, flow.TokenHash
	ticket, err := oauthFlow(dbx.DB, approvalPurpose, r, id, 5*time.Minute)
	if err != nil {
		oauthFail(c, 500, "server_error")
		return
	}
	data := common.H{"ticket": ticket, "name": app.Name, "client_id": app.ID, "callback": r.Callback, "username": user.Username, "keys": r.Keys}
	if grant.ParentID != nil {
		view, err := grant.view(dbx.DB)
		if err != nil {
			oauthFail(c, 500, "server_error")
			return
		}
		data["existing"] = view
	}
	if r.Keys {
		data["options"] = oauthOptions(user.Group)
	}
	common.CtxApiSuccess(c, data)
}

func OAuthConsent(c contract.Context) {
	id, _ := authtoken.ReadSessionAuthIdentity(c)
	var in struct {
		Request, Ticket, Decision string
		Policy oauthPolicy
	}
	if c.BindJSON(&in) != nil || !slices.Contains([]string{"deny", "login", "keys"}, in.Decision) {
		oauthFail(c, 400, "invalid_request")
		return
	}
	var callback string
	_, err := ConsumeAuthFlowWithAction(in.Ticket, AuthFlowMatch{Purpose: approvalPurpose, UserId: id.UserID, SessionId: id.SessionID},
		func(tx *gorm.DB, flow *AuthFlow) error {
			var r oauthRequest
			if common.UnmarshalJsonStr(flow.Payload, &r) != nil || authFlowTokenHash(in.Request) != r.RequestHash || (in.Decision == "keys" && !r.Keys) {
				return ErrAuthFlowInvalid
			}
			app, err := r.app(tx)
			if err != nil {
				return err
			}
			user, err := oauthSession(tx, id.UserID, id.SessionID)
			if err != nil {
				return err
			}
			now := time.Now()
			res := tx.Model(&AuthFlow{}).Where("token_hash = ? AND purpose = ? AND consumed_at IS NULL AND expires_at > ?", r.RequestHash, requestPurpose, now).Update("consumed_at", now)
			if res.Error != nil || res.RowsAffected != 1 {
				return ErrAuthFlowInvalid
			}
			values := url.Values{"state": {r.State}}
			if in.Decision == "deny" {
				values.Set("error", "access_denied")
				callback = r.Callback+"?"+values.Encode()
				return nil
			}
			r.Keys = in.Decision == "keys"
			var g OAuthGrant
			result := dbx.LockForUpdate(tx).Where("user_id = ? AND client_id = ?", id.UserID, app.ID).Limit(1).Find(&g)
			if result.Error != nil || g.Version != r.GrantVersion {
				return errGrantConflict
			}
			if g.ID == 0 {
				g = OAuthGrant{UserID: id.UserID, ClientID: app.ID, Subject: oauthRandom(), Version: 1}
				if err := tx.Create(&g).Error; err != nil {
					return err
				}
			}
			change := g.Revoked
			g.Revoked = false
			if r.Keys && g.ParentID == nil {
				parent := Token{UserId: id.UserID, Kind: OAuthParent, Key: oauthPrefix+oauthRandom(), Name: app.Name,
					CreatedTime: now.Unix(), AccessedTime: now.Unix(), Status: common.TokenStatusEnabled}
				if err := in.Policy.apply(&parent, true); err != nil {
					return err
				}
				if err := insertLimitedToken(tx, &parent); err != nil {
					return err
				}
				g.ParentID, change = &parent.Id, true
				if err := g.setGroups(tx, user.Group, *in.Policy.Groups); err != nil {
					return err
				}
			}
			if change {
				if err := g.advance(tx); err != nil {
					return err
				}
			}
			r.GrantVersion = g.Version
			code, err := oauthFlow(tx, codePurpose, r, id, time.Minute)
			if err != nil {
				return err
			}
			values.Set("code", code)
			callback = r.Callback+"?"+values.Encode()
			return g.record(tx, "consent", "")
		})
	if err != nil {
		oauthFail(c, 409, "invalid_grant")
		return
	}
	common.CtxApiSuccess(c, common.H{"redirect": callback})
}

func oauthClientAuth(c contract.Context) (*OAuthClient, bool) {
	client, secret, ok := c.HTTPRequest().BasicAuth()
	var app OAuthClient
	if !ok || dbx.DB.Where("id = ?", client).First(&app).Error != nil || client != app.ID || !app.Enabled ||
		!hmac.Equal([]byte(app.SecretHash), []byte(oauthDigest("client", secret))) {
		c.SetHeader("WWW-Authenticate", "Basic")
		oauthFail(c, 401, "invalid_client")
		return nil, false
	}
	return &app, true
}

func OAuthExchange(c contract.Context) {
	app, ok := oauthClientAuth(c)
	if !ok {
		return
	}
	if c.RawQuery() != "" || c.ContentType() != "application/x-www-form-urlencoded" || c.ParseForm() != nil || !oauthSingle(c.PostFormValues()) {
		oauthFail(c, 400, "invalid_request")
		return
	}
	form := url.Values(c.PostFormValues())
	if strings.EqualFold(strings.TrimRight(c.Path(), "/"), "/api/oauth2/revoke") {
		if form.Get("token") == "" || dbx.DB.Where("client_id = ? AND digest = ?", app.ID, oauthDigest("access", form.Get("token"))).Delete(&OAuthAccess{}).Error != nil {
			oauthFail(c, 400, "invalid_request")
			return
		}
		c.Status(200)
		return
	}
	verifier := form.Get("code_verifier")
	if form.Get("grant_type") != "authorization_code" || !verifierPattern.MatchString(verifier) {
		oauthFail(c, 400, "invalid_request")
		return
	}
	signer, err := oauthSigner()
	if err != nil {
		oauthFail(c, 503, "temporarily_unavailable")
		return
	}
	code := form.Get("code")
	digest := sha256.Sum256([]byte(verifier))
	var output common.H
	_, err = ConsumeAuthFlowWithAction(code, AuthFlowMatch{Purpose: codePurpose, Provider: app.ID}, func(tx *gorm.DB, flow *AuthFlow) error {
		var r oauthRequest
		if common.UnmarshalJsonStr(flow.Payload, &r) != nil || r.Client != app.ID || r.Callback != form.Get("redirect_uri") ||
			r.Challenge != base64.RawURLEncoding.EncodeToString(digest[:]) {
			return ErrAuthFlowInvalid
		}
		if _, err := r.app(tx); err != nil {
			return err
		}
		if _, err := oauthSession(tx, flow.UserId, flow.SessionId); err != nil {
			return err
		}
		var g OAuthGrant
		if dbx.LockForUpdate(tx).Where("client_id = ? AND user_id = ?", app.ID, flow.UserId).First(&g).Error != nil || g.Revoked || g.Version != r.GrantVersion {
			return ErrAuthFlowInvalid
		}
		now := time.Now().Unix()
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"iss": oauthIssuer(), "aud": app.ID, "sub": g.Subject, "nonce": r.Nonce, "iat": now, "exp": now+300})
		token.Header["kid"] = oauthJWK(&signer.PublicKey)["kid"]
		signed, err := token.SignedString(signer)
		if err != nil {
			return err
		}
		raw := "oa1_"+oauthRandom()
		access := OAuthAccess{Digest: oauthDigest("access", raw), CodeHash: flow.TokenHash, GrantID: g.ID, UserID: g.UserID,
			ClientID: app.ID, ClientVersion: r.ClientVersion, Version: g.Version, Keys: r.Keys, Expires: now+300}
		scope := "openid"
		if r.Keys {
			scope += " keys:issue"
		}
		output = common.H{"access_token": raw, "token_type": "Bearer", "id_token": signed, "expires_in": 300, "scope": scope}
		return tx.Create(&access).Error
	})
	if err != nil {
		if err == ErrAuthFlowConsumed {
			dbx.DB.Where("code_hash = ? AND client_id = ?", authFlowTokenHash(code), app.ID).Delete(&OAuthAccess{})
		}
		oauthFail(c, 400, "invalid_grant")
		return
	}
	_ = c.JSON(200, output)
}
