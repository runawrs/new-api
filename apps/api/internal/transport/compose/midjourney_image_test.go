package compose

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/internal/relay"
	"github.com/QuantumNous/new-api/internal/task"
	"github.com/QuantumNous/new-api/internal/transport/contract"
	"github.com/QuantumNous/new-api/internal/transport/testutil"
	"github.com/stretchr/testify/require"
)

func TestMidjourneyImageRequiresOwner(t *testing.T) {
	db := setupModelsReachabilityDB(t)
	require.NoError(t, db.AutoMigrate(&task.Midjourney{}))
	require.NoError(t, db.Create(&task.Midjourney{UserId: 17, MjId: "private", ImageUrl: "invalid"}).Error)
	for _, tc := range []struct {
		userID int
		path   string
		status int
	}{
		{0, "/mj/image/private", http.StatusUnauthorized},
		{18, "/mj/image/private", http.StatusNotFound},
		{18, "/mj/image/absent", http.StatusNotFound},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		resp := testutil.ServeBufferedRoute(t, http.MethodGet, "/mj/image/:id", []contract.Middleware{
			func(c contract.Context) {
				c.Set("id", tc.userID)
				c.Next()
			},
		}, relay.RelayMidjourneyImage, req)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, tc.status, resp.StatusCode)
	}
}
