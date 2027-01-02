package middleware

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/internal/constant"
	"github.com/QuantumNous/new-api/internal/transport/fiberadapter"
	"github.com/stretchr/testify/require"
)

func TestPaymentWebhookBodyLimit(t *testing.T) {
	previous := constant.AnonymousRequestBodyLimitKB
	t.Cleanup(func() { constant.AnonymousRequestBodyLimitKB = previous })
	for _, tc := range []struct {
		name                  string
		limitKB, size         int
		unknownLength, reject bool
	}{
		{"preserve exact signed bytes", 1, 1024, false, false},
		{"honor stricter configured limit", 1, 1025, false, true},
		{"unknown length", 1, 1025, true, true},
		{"hard cap when disabled", 0, 1<<20 + 1, true, true},
		{"hard cap when raised", 4096, 1<<20 + 1, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			constant.AnonymousRequestBodyLimitKB = tc.limitKB
			body := bytes.Repeat([]byte(" "), tc.size)
			copy(body, "{\"id\":\"event\"}\n")
			req := httptest.NewRequest(http.MethodPost, "/api/stripe/webhook", bytes.NewReader(body))
			if tc.unknownLength {
				req.ContentLength = -1
			}
			ctx, rec := fiberadapter.NewSyntheticContext(req)
			PaymentWebhookBodyLimit(ctx)
			if tc.reject {
				require.True(t, ctx.IsAborted())
				require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
				return
			}
			require.False(t, ctx.IsAborted())
			got, err := ctx.RawBody()
			require.NoError(t, err)
			require.Equal(t, body, got)
		})
	}
}
