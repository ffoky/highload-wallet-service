package httphandler_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"wallet/internal/domain"
	transporthttp "wallet/internal/transport/http"
	"wallet/internal/transport/http/mocks"
)

func newTestServer(t *testing.T, svc transporthttp.WalletService) *httptest.Server {
	t.Helper()
	handler := transporthttp.NewHandler(svc)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	router, err := transporthttp.NewRouter(handler, log, 5*time.Second)
	require.NoError(t, err)
	return httptest.NewServer(router)
}

func TestPerformOperation(t *testing.T) {
	walletID := uuid.New()

	tests := []struct {
		name       string
		body       string
		setupMock  func(m *mocks.MockWalletService)
		wantStatus int
		wantCode   string
	}{
		{
			name: "deposit success",
			body: fmt.Sprintf(`{"walletId":"%s","operationType":"DEPOSIT","amount":500}`, walletID),
			setupMock: func(m *mocks.MockWalletService) {
				m.EXPECT().PerformOperation(gomock.Any(), walletID, domain.OperationDeposit, int64(500)).
					Return(int64(1500), nil)
			},
			wantStatus: http.StatusOK,
		},
		{
			name: "insufficient funds",
			body: fmt.Sprintf(`{"walletId":"%s","operationType":"WITHDRAW","amount":10000}`, walletID),
			setupMock: func(m *mocks.MockWalletService) {
				m.EXPECT().PerformOperation(gomock.Any(), walletID, domain.OperationWithdraw, int64(10000)).
					Return(int64(0), domain.ErrInsufficientFunds)
			},
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   "INSUFFICIENT_FUNDS",
		},
		{
			name: "wallet not found",
			body: fmt.Sprintf(`{"walletId":"%s","operationType":"WITHDRAW","amount":100}`, walletID),
			setupMock: func(m *mocks.MockWalletService) {
				m.EXPECT().PerformOperation(gomock.Any(), walletID, domain.OperationWithdraw, int64(100)).
					Return(int64(0), domain.ErrWalletNotFound)
			},
			wantStatus: http.StatusNotFound,
			wantCode:   "WALLET_NOT_FOUND",
		},
		{
			name:       "invalid amount rejected by validator",
			body:       fmt.Sprintf(`{"walletId":"%s","operationType":"DEPOSIT","amount":0}`, walletID),
			setupMock:  func(_ *mocks.MockWalletService) {},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "invalid operation type rejected by validator",
			body:       fmt.Sprintf(`{"walletId":"%s","operationType":"TRANSFER","amount":100}`, walletID),
			setupMock:  func(_ *mocks.MockWalletService) {},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "invalid uuid rejected by validator",
			body:       `{"walletId":"not-a-uuid","operationType":"DEPOSIT","amount":100}`,
			setupMock:  func(_ *mocks.MockWalletService) {},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "malformed json rejected",
			body:       `{not json`,
			setupMock:  func(_ *mocks.MockWalletService) {},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "missing required field rejected",
			body:       fmt.Sprintf(`{"walletId":"%s","amount":100}`, walletID),
			setupMock:  func(_ *mocks.MockWalletService) {},
			wantStatus: http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			svc := mocks.NewMockWalletService(ctrl)
			tt.setupMock(svc)

			srv := newTestServer(t, svc)
			defer srv.Close()

			resp, err := srv.Client().Post(
				srv.URL+"/api/v1/wallet",
				"application/json",
				bytes.NewBufferString(tt.body),
			)
			require.NoError(t, err)
			defer resp.Body.Close()

			require.Equal(t, tt.wantStatus, resp.StatusCode)

			if tt.wantCode != "" {
				var body map[string]any
				require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
				require.Equal(t, tt.wantCode, body["code"])
			}
		})
	}
}

func TestPerformOperation_Idempotent(t *testing.T) {
	walletID := uuid.New()
	idempotencyKey := uuid.New()

	t.Run("routes to idempotent method when key provided", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		svc := mocks.NewMockWalletService(ctrl)
		svc.EXPECT().
			PerformOperationIdempotent(gomock.Any(), walletID, domain.OperationDeposit, int64(500), idempotencyKey).
			Return(int64(1500), nil)

		srv := newTestServer(t, svc)
		defer srv.Close()

		body := fmt.Sprintf(`{"walletId":"%s","operationType":"DEPOSIT","amount":500}`, walletID)
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/wallet", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", idempotencyKey.String())

		resp, err := srv.Client().Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode)
	})

	t.Run("routes to regular method when no key", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		svc := mocks.NewMockWalletService(ctrl)
		svc.EXPECT().
			PerformOperation(gomock.Any(), walletID, domain.OperationDeposit, int64(500)).
			Return(int64(1500), nil)

		srv := newTestServer(t, svc)
		defer srv.Close()

		body := fmt.Sprintf(`{"walletId":"%s","operationType":"DEPOSIT","amount":500}`, walletID)
		resp, err := srv.Client().Post(srv.URL+"/api/v1/wallet", "application/json", bytes.NewBufferString(body))
		require.NoError(t, err)
		defer resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode)
	})

	t.Run("invalid idempotency key uuid returns 400", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		svc := mocks.NewMockWalletService(ctrl)

		srv := newTestServer(t, svc)
		defer srv.Close()

		body := fmt.Sprintf(`{"walletId":"%s","operationType":"DEPOSIT","amount":500}`, walletID)
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/wallet", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "not-a-uuid")

		resp, err := srv.Client().Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})
}

func TestGetWallet(t *testing.T) {
	walletID := uuid.New()

	t.Run("success", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		svc := mocks.NewMockWalletService(ctrl)
		svc.EXPECT().GetBalance(gomock.Any(), walletID).Return(int64(2500), nil)

		srv := newTestServer(t, svc)
		defer srv.Close()

		resp, err := srv.Client().Get(srv.URL + "/api/v1/wallets/" + walletID.String())
		require.NoError(t, err)
		defer resp.Body.Close()

		require.Equal(t, http.StatusOK, resp.StatusCode)

		var body map[string]any
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
		require.InDelta(t, float64(2500), body["balance"], 0)
		require.Equal(t, walletID.String(), body["walletId"])
	})

	t.Run("not found", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		svc := mocks.NewMockWalletService(ctrl)
		svc.EXPECT().GetBalance(gomock.Any(), walletID).Return(int64(0), domain.ErrWalletNotFound)

		srv := newTestServer(t, svc)
		defer srv.Close()

		resp, err := srv.Client().Get(srv.URL + "/api/v1/wallets/" + walletID.String())
		require.NoError(t, err)
		defer resp.Body.Close()

		require.Equal(t, http.StatusNotFound, resp.StatusCode)

		var body map[string]any
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
		require.Equal(t, "WALLET_NOT_FOUND", body["code"])
	})

	t.Run("invalid uuid in path", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		svc := mocks.NewMockWalletService(ctrl)

		srv := newTestServer(t, svc)
		defer srv.Close()

		resp, err := srv.Client().Get(srv.URL + "/api/v1/wallets/not-a-uuid")
		require.NoError(t, err)
		defer resp.Body.Close()

		require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})
}

func TestRequestIDPropagation(t *testing.T) {
	ctrl := gomock.NewController(t)
	svc := mocks.NewMockWalletService(ctrl)
	svc.EXPECT().GetBalance(gomock.Any(), gomock.Any()).Return(int64(100), nil)

	srv := newTestServer(t, svc)
	defer srv.Close()

	req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/wallets/"+uuid.NewString(), nil)
	require.NoError(t, err)
	req.Header.Set("X-Request-Id", "custom-id-123")

	resp, err := srv.Client().Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, "custom-id-123", resp.Header.Get("X-Request-Id"))
}

func TestRequestIDGenerated(t *testing.T) {
	ctrl := gomock.NewController(t)
	svc := mocks.NewMockWalletService(ctrl)
	svc.EXPECT().GetBalance(gomock.Any(), gomock.Any()).Return(int64(100), nil)

	srv := newTestServer(t, svc)
	defer srv.Close()

	resp, err := srv.Client().Get(srv.URL + "/api/v1/wallets/" + uuid.NewString())
	require.NoError(t, err)
	defer resp.Body.Close()

	require.NotEmpty(t, resp.Header.Get("X-Request-Id"))
}
