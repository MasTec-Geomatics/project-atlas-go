package telemetry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"go.opentelemetry.io/contrib/bridges/otelslog"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

func Setup(ctx context.Context, service, environment, version string) (*slog.Logger, func(context.Context) error, error) {
	var handler slog.Handler = slog.NewJSONHandler(os.Stdout, nil)
	shutdown := func(context.Context) error { return nil }
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != "" {
		res := resource.NewSchemaless(
			attribute.String("service.name", service),
			attribute.String("service.version", version),
			attribute.String("deployment.environment.name", environment),
		)
		logExporter, err := otlploghttp.New(ctx)
		if err != nil {
			return nil, nil, errors.New("initialize OTLP log exporter")
		}
		metricExporter, err := otlpmetrichttp.New(ctx)
		if err != nil {
			return nil, nil, errors.Join(errors.New("initialize OTLP metric exporter"), cleanShutdown(ctx, logExporter.Shutdown))
		}
		traceExporter, err := otlptracehttp.New(ctx)
		if err != nil {
			return nil, nil, errors.Join(errors.New("initialize OTLP trace exporter"), cleanShutdown(ctx, logExporter.Shutdown, metricExporter.Shutdown))
		}

		logs := sdklog.NewLoggerProvider(sdklog.WithResource(res), sdklog.WithProcessor(sdklog.NewBatchProcessor(logExporter)))
		metrics := sdkmetric.NewMeterProvider(sdkmetric.WithResource(res), sdkmetric.WithReader(sdkmetric.NewPeriodicReader(metricExporter)))
		traces := sdktrace.NewTracerProvider(sdktrace.WithResource(res), sdktrace.WithBatcher(traceExporter))
		otel.SetMeterProvider(metrics)
		otel.SetTracerProvider(traces)
		otel.SetTextMapPropagator(propagation.TraceContext{})
		// Exporter diagnostics can include endpoints or credentials supplied in configuration.
		otel.SetErrorHandler(otel.ErrorHandlerFunc(func(error) { slog.Warn("telemetry_export_failed") }))
		handler = slog.NewMultiHandler(handler, otelslog.NewHandler(service, otelslog.WithLoggerProvider(logs)))
		shutdown = func(ctx context.Context) error {
			return cleanShutdown(ctx, traces.Shutdown, metrics.Shutdown, logs.Shutdown)
		}
	}
	return slog.New(handler).With("service", service, "environment", environment, "version", version), shutdown, nil
}

func cleanShutdown(ctx context.Context, shutdowns ...func(context.Context) error) error {
	failed := 0
	for _, stop := range shutdowns {
		if stop(ctx) != nil {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d telemetry exporters failed to shut down", failed)
	}
	return nil
}
