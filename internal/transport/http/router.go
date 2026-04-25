package httphandler

import (
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	oapimiddleware "github.com/oapi-codegen/nethttp-middleware"

	"wallet/internal/transport/http/openapi"
)

func NewRouter(handler *Handler, log *slog.Logger, requestTimeout time.Duration) (http.Handler, error) {
	swagger, err := openapi.GetSwagger()
	if err != nil {
		return nil, fmt.Errorf("get swagger: %w", err)
	}
	swagger.Servers = nil

	r := chi.NewRouter()

	r.Use(Recoverer(log))
	r.Use(RequestID)
	r.Use(Logger(log))
	r.Use(Timeout(requestTimeout))
	r.Use(oapimiddleware.OapiRequestValidator(swagger))

	strict := openapi.NewStrictHandler(handler, nil)
	openapi.HandlerFromMux(strict, r)

	return r, nil
}
