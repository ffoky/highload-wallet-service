package httphandler

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"wallet/internal/domain"
	"wallet/internal/transport/http/openapi"
)

//go:generate mockgen -source=handler.go -destination=mocks/wallet_service_mock.go -package=mocks

type WalletService interface {
	PerformOperation(ctx context.Context, id uuid.UUID, op domain.OperationType, amount int64) (int64, error)
	PerformOperationIdempotent(ctx context.Context, id uuid.UUID, op domain.OperationType, amount int64, key uuid.UUID) (int64, error)
	GetBalance(ctx context.Context, id uuid.UUID) (int64, error)
}

type Handler struct {
	service WalletService
}

func NewHandler(service WalletService) *Handler {
	return &Handler{service: service}
}

var _ openapi.StrictServerInterface = (*Handler)(nil)

func (h *Handler) PerformOperation(
	ctx context.Context,
	req openapi.PerformOperationRequestObject,
) (openapi.PerformOperationResponseObject, error) {
	idempotencyHeader := req.Params.IdempotencyKey

	var (
		balance int64
		err     error
	)

	if idempotencyHeader != nil {
		key := *idempotencyHeader
		balance, err = h.service.PerformOperationIdempotent(
			ctx,
			req.Body.WalletId,
			domain.OperationType(req.Body.OperationType),
			req.Body.Amount,
			key,
		)
	} else {
		balance, err = h.service.PerformOperation(
			ctx,
			req.Body.WalletId,
			domain.OperationType(req.Body.OperationType),
			req.Body.Amount,
		)
	}

	if err != nil {
		return mapOperationError(err)
	}

	return openapi.PerformOperation200JSONResponse{
		WalletId: req.Body.WalletId,
		Balance:  balance,
	}, nil
}

func (h *Handler) GetWallet(
	ctx context.Context,
	req openapi.GetWalletRequestObject,
) (openapi.GetWalletResponseObject, error) {
	balance, err := h.service.GetBalance(ctx, req.WalletId)
	if err != nil {
		return mapGetError(err), nil
	}

	return openapi.GetWallet200JSONResponse{
		WalletId: req.WalletId,
		Balance:  balance,
	}, nil
}

func mapOperationError(err error) (openapi.PerformOperationResponseObject, error) {
	switch {
	case errors.Is(err, domain.ErrInvalidAmount), errors.Is(err, domain.ErrInvalidOperation):
		return openapi.PerformOperation400JSONResponse{
			BadRequestJSONResponse: openapi.BadRequestJSONResponse{
				Code:    "INVALID_REQUEST",
				Message: err.Error(),
			},
		}, nil
	case errors.Is(err, domain.ErrWalletNotFound):
		return openapi.PerformOperation404JSONResponse{
			NotFoundJSONResponse: openapi.NotFoundJSONResponse{
				Code:    "WALLET_NOT_FOUND",
				Message: "wallet not found",
			},
		}, nil
	case errors.Is(err, domain.ErrInsufficientFunds):
		return openapi.PerformOperation422JSONResponse{
			UnprocessableEntityJSONResponse: openapi.UnprocessableEntityJSONResponse{
				Code:    "INSUFFICIENT_FUNDS",
				Message: "insufficient funds",
			},
		}, nil
	default:
		return nil, err
	}
}

func mapGetError(err error) openapi.GetWalletResponseObject {
	switch {
	case errors.Is(err, domain.ErrWalletNotFound):
		return openapi.GetWallet404JSONResponse{
			NotFoundJSONResponse: openapi.NotFoundJSONResponse{
				Code:    "WALLET_NOT_FOUND",
				Message: "wallet not found",
			},
		}
	default:
		return openapi.GetWallet400JSONResponse{
			BadRequestJSONResponse: openapi.BadRequestJSONResponse{
				Code:    "INTERNAL_ERROR",
				Message: "internal error",
			},
		}
	}
}
