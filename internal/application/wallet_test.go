package application_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"wallet/internal/application"
	"wallet/internal/application/mocks"
	"wallet/internal/domain"
)

func TestWalletService_PerformOperation(t *testing.T) {
	walletID := uuid.New()

	tests := []struct {
		name        string
		op          domain.OperationType
		amount      int64
		setupMock   func(m *mocks.MockWalletRepository)
		wantBalance int64
		wantErr     error
	}{
		{
			name:   "deposit success",
			op:     domain.OperationDeposit,
			amount: 500,
			setupMock: func(m *mocks.MockWalletRepository) {
				m.EXPECT().Deposit(gomock.Any(), walletID, int64(500)).Return(int64(1500), nil)
			},
			wantBalance: 1500,
		},
		{
			name:   "withdraw success",
			op:     domain.OperationWithdraw,
			amount: 300,
			setupMock: func(m *mocks.MockWalletRepository) {
				m.EXPECT().Withdraw(gomock.Any(), walletID, int64(300)).Return(int64(700), nil)
			},
			wantBalance: 700,
		},
		{
			name:   "withdraw insufficient funds",
			op:     domain.OperationWithdraw,
			amount: 10000,
			setupMock: func(m *mocks.MockWalletRepository) {
				m.EXPECT().Withdraw(gomock.Any(), walletID, int64(10000)).Return(int64(0), domain.ErrInsufficientFunds)
			},
			wantErr: domain.ErrInsufficientFunds,
		},
		{
			name:      "negative amount rejected",
			op:        domain.OperationDeposit,
			amount:    -100,
			setupMock: func(_ *mocks.MockWalletRepository) {},
			wantErr:   domain.ErrInvalidAmount,
		},
		{
			name:      "zero amount rejected",
			op:        domain.OperationDeposit,
			amount:    0,
			setupMock: func(_ *mocks.MockWalletRepository) {},
			wantErr:   domain.ErrInvalidAmount,
		},
		{
			name:      "unknown operation type",
			op:        "TRANSFER",
			amount:    100,
			setupMock: func(_ *mocks.MockWalletRepository) {},
			wantErr:   domain.ErrInvalidOperation,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repo := mocks.NewMockWalletRepository(ctrl)
			tt.setupMock(repo)

			svc := application.NewWalletService(repo)
			balance, err := svc.PerformOperation(context.Background(), walletID, tt.op, tt.amount)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.wantBalance, balance)
		})
	}
}

func TestWalletService_GetBalance(t *testing.T) {
	walletID := uuid.New()

	t.Run("success", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		repo := mocks.NewMockWalletRepository(ctrl)
		repo.EXPECT().GetBalance(gomock.Any(), walletID).Return(int64(2500), nil)

		svc := application.NewWalletService(repo)
		balance, err := svc.GetBalance(context.Background(), walletID)

		require.NoError(t, err)
		require.Equal(t, int64(2500), balance)
	})

	t.Run("not found", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		repo := mocks.NewMockWalletRepository(ctrl)
		repo.EXPECT().GetBalance(gomock.Any(), walletID).Return(int64(0), domain.ErrWalletNotFound)

		svc := application.NewWalletService(repo)
		_, err := svc.GetBalance(context.Background(), walletID)

		require.ErrorIs(t, err, domain.ErrWalletNotFound)
	})
}
