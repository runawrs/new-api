package annualrecap

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/internal/common"
	"github.com/QuantumNous/new-api/internal/identity"
	"github.com/QuantumNous/new-api/internal/transport/contract"
	"github.com/QuantumNous/new-api/internal/transport/testutil"
	"github.com/QuantumNous/new-api/internal/usage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAuthenticatedReportLifecycle(t *testing.T) {
	db := fixture(t)
	require.NoError(t, db.Create(&usage.Log{UserId: 7, Type: 2, CreatedAt: start + 600, Quota: 300000, ModelName: "deepseek-chat"}).Error)
	require.NoError(t, prepare(t.Context(), at(cutoff+45)))
	old := clock
	t.Cleanup(func() { clock = old })
	now := cutoff - 1
	clock = func() time.Time { return time.Unix(now, 0) }
	id := 7
	call := func(method string, h contract.Handler) common.H {
		t.Helper()
		req := httptest.NewRequest(method, "/recap", strings.NewReader(`{"user_id":7,"amount":999}`))
		res := testutil.ServeBufferedRoute(t, method, "/recap", nil, func(c contract.Context) { c.Set("id", id); h(c) }, req)
		defer res.Body.Close()
		var out common.H
		require.NoError(t, common.DecodeJson(res.Body, &out))
		return out
	}
	for _, second := range []int64{cutoff - 1, cutoff, launch - 1} {
		now = second
		hidden := call("GET", Status)["data"].(map[string]any)
		assert.Equal(t, false, hidden["visible"])
		assert.EqualValues(t, launch-now, hidden["retryAfter"])
		assert.Equal(t, false, call("GET", Report)["success"])
		assert.Equal(t, false, call("POST", Seen)["success"])
		assert.Equal(t, false, call("POST", Claim)["success"])
	}
	now = launch
	id = 8
	assert.Equal(t, false, call("GET", Report)["success"])
	assert.Equal(t, false, call("POST", Claim)["success"])
	assert.NotContains(t, call("GET", Status)["data"], "retryAfter")
	id = 7
	require.NoError(t, db.Model(&Snapshot{}).Where("user_id = ?", id).Update("pending", true).Error)
	waiting := call("GET", Status)["data"].(map[string]any)
	assert.Equal(t, false, waiting["visible"])
	assert.EqualValues(t, 1, waiting["retryAfter"])
	assert.Equal(t, false, call("POST", Seen)["success"])
	assert.Equal(t, false, call("GET", Report)["success"])
	assert.Equal(t, false, call("POST", Claim)["success"])
	require.NoError(t, prepare(t.Context(), clock))
	assert.Equal(t, true, call("GET", Status)["data"].(map[string]any)["auto"])
	assert.Equal(t, true, call("POST", Seen)["data"].(map[string]any)["show"])
	assert.Equal(t, false, call("POST", Seen)["data"].(map[string]any)["show"])
	data := call("GET", Report)["data"].(map[string]any)
	assert.Equal(t, "deepseek", data["favoriteModelKey"])
	assert.Equal(t, "30.00", data["totalSpent"])
	assert.Equal(t, false, data["claimed"])
	var user identity.User
	require.NoError(t, db.First(&user, 7).Error)
	assert.Equal(t, 120, user.Quota)
	result := call("POST", Claim)["data"].(map[string]any)
	assert.Equal(t, data["amount"], result["amount"])
	assert.Equal(t, result, call("POST", Claim)["data"])
	assert.Equal(t, true, call("GET", Report)["data"].(map[string]any)["claimed"])
	t.Setenv("ANNUAL_RECAP_MODE", "off")
	assert.Equal(t, false, call("GET", Report)["success"])
}

func TestEarlyAccessIsReadOnlyAndExpires(t *testing.T) {
	db := fixture(t)
	old := clock
	t.Cleanup(func() { clock = old })
	now := cutoff - 60
	clock = func() time.Time { return time.Unix(now, 0) }
	id := 7
	call := func(method string, handler contract.Handler) common.H {
		t.Helper()
		req := httptest.NewRequest(method, "/recap?user_id=3&preview=true", strings.NewReader(`{"user_id":3,"preview":true}`))
		res := testutil.ServeBufferedRoute(t, method, "/recap", nil, func(c contract.Context) { c.Set("id", id); handler(c) }, req)
		defer res.Body.Close()
		var out common.H
		require.NoError(t, common.DecodeJson(res.Body, &out))
		return out
	}
	data := func(h contract.Handler) map[string]any {
		t.Helper()
		out := call("GET", h)
		require.Equal(t, true, out["success"])
		return out["data"].(map[string]any)
	}
	require.NoError(t, db.Create(&identity.User{Id: 3, Username: "preview", AffCode: "pre3", Status: 1, Quota: 120}).Error)
	require.NoError(t, db.Create(&usage.Log{UserId: 7, Type: 2, CreatedAt: start + 1, Quota: 300000}).Error)
	assert.Equal(t, false, data(Status)["visible"])
	assert.Equal(t, false, call("GET", Report)["success"])
	id = 3
	assert.Equal(t, true, data(Status)["preview"])
	assert.Equal(t, true, data(Report)["sample"])
	require.NoError(t, db.Create(&[]usage.Log{
		{UserId: 3, Type: 2, CreatedAt: now, Quota: 10000},
		{UserId: 3, Type: 2, CreatedAt: cutoff - 1, Quota: 40000},
		{UserId: 3, Type: 2, CreatedAt: cutoff, Quota: 90000},
	}).Error)
	report := data(Report)
	assert.Equal(t, "1.00", report["totalSpent"])
	assert.Equal(t, true, report["preview"])
	assert.NotContains(t, report, "sample")
	assert.Equal(t, false, call("POST", Seen)["success"])
	assert.Equal(t, false, call("POST", Claim)["success"])
	for _, table := range []any{&Campaign{}, &Snapshot{}, &Receipt{}} {
		var count int64
		require.NoError(t, db.Model(table).Count(&count).Error)
		assert.Zero(t, count)
	}
	t.Setenv("ANNUAL_RECAP_MODE", "off")
	assert.Equal(t, false, data(Status)["visible"])
	assert.Equal(t, false, call("GET", Report)["success"])
	t.Setenv("ANNUAL_RECAP_MODE", "")
	now = launch - 1
	require.NoError(t, prepare(t.Context(), clock))
	assert.Equal(t, "5.00", data(Report)["totalSpent"])
	assert.Equal(t, false, call("POST", Claim)["success"])
	var u identity.User
	require.NoError(t, db.First(&u, 3).Error)
	assert.Equal(t, 120, u.Quota)
	now = launch
	assert.NotContains(t, data(Status), "preview")
	assert.Equal(t, true, data(Status)["auto"])
	assert.NotContains(t, data(Report), "preview")
	assert.Equal(t, false, data(Report)["claimed"])
	assert.Equal(t, true, call("POST", Claim)["success"])
	assert.Equal(t, true, data(Report)["claimed"])
}
