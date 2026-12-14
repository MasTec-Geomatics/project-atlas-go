package telemetry

import (
	"crypto/rand"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

func HTTP(logger *slog.Logger) (func(http.Handler) http.Handler, error) {
	meter := otel.Meter("atlas/http")
	requests, err := meter.Int64Counter("atlas.http.requests")
	if err != nil {
		return nil, err
	}
	duration, err := meter.Float64Histogram("atlas.http.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	tracer := otel.Tracer("atlas/http")
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			requestID := rand.Text()
			w.Header().Set("X-Request-ID", requestID)
			parent := otel.GetTextMapPropagator().Extract(r.Context(), propagation.HeaderCarrier(r.Header))
			ctx, span := tracer.Start(parent, "HTTP request", trace.WithSpanKind(trace.SpanKindServer))
			defer span.End()

			response := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			aborted, panicked := serve(response, r.WithContext(ctx), next)
			route := chi.RouteContext(r.Context()).RoutePattern()
			if route == "" {
				route = "unmatched"
			}
			status := response.Status()
			if aborted {
				status = http.StatusInternalServerError
			} else if status == 0 {
				status = http.StatusOK
			}
			elapsed := time.Since(start)
			attrs := []attribute.KeyValue{
				attribute.String("http.route", route),
				attribute.Int("http.response.status_code", status),
			}
			span.SetName(route)
			span.SetAttributes(attrs...)
			if status >= 500 {
				span.SetStatus(codes.Error, http.StatusText(status))
			}
			requests.Add(ctx, 1, metric.WithAttributes(attrs...))
			duration.Record(ctx, elapsed.Seconds(), metric.WithAttributes(attrs...))

			level := slog.LevelInfo
			if status >= 500 {
				level = slog.LevelWarn
			}
			if panicked {
				level = slog.LevelError
				span.AddEvent("handler_panic")
			}
			logger.Log(ctx, level, "http_request", "request_id", requestID,
				"route", route, "status", status, "handler_panic", panicked, "duration_ms", elapsed.Milliseconds(),
				"trace_id", span.SpanContext().TraceID().String())
			if aborted {
				panic(http.ErrAbortHandler)
			}
		})
	}, nil
}

// Keep recovery inside instrumentation. Never expose panic values in logs,
// and abort a partially written response instead of appending an error body.
func serve(w middleware.WrapResponseWriter, r *http.Request, next http.Handler) (abort, panicked bool) {
	defer func() {
		if failure := recover(); failure != nil {
			panicked = failure != http.ErrAbortHandler
			if !panicked || w.Status() != 0 {
				abort = true
				return
			}
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		}
	}()
	next.ServeHTTP(w, r)
	return false, false
}
