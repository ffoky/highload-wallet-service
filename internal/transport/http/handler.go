package httphandler

import (
	"context"
	"errors"
	"fmt"

	"wallet/internal/domain"
	"wallet/internal/transport/http/openapi"
)

const (
	errCodeInvalidRequest    = "INVALID_REQUEST"
	errCodeWalletNotFound    = "WALLET_NOT_FOUND"
	errCodeInsufficientFunds = "INSUFFICIENT_FUNDS"
)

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
		if errors.Is(err, domain.ErrWalletNotFound) {
			return openapi.GetWallet404JSONResponse{
				NotFoundJSONResponse: openapi.NotFoundJSONResponse{
					Code:    errCodeWalletNotFound,
					Message: "wallet not found",
				},
			}, nil
		}
		return nil, fmt.Errorf("get wallet: %w", err)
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
				Code:    errCodeInvalidRequest,
				Message: err.Error(),
			},
		}, nil
	case errors.Is(err, domain.ErrWalletNotFound):
		return openapi.PerformOperation404JSONResponse{
			NotFoundJSONResponse: openapi.NotFoundJSONResponse{
				Code:    errCodeWalletNotFound,
				Message: "wallet not found",
			},
		}, nil
	case errors.Is(err, domain.ErrInsufficientFunds):
		return openapi.PerformOperation422JSONResponse{
			UnprocessableEntityJSONResponse: openapi.UnprocessableEntityJSONResponse{
				Code:    errCodeInsufficientFunds,
				Message: "insufficient funds",
			},
		}, nil
	default:
		return nil, err
	}
}
