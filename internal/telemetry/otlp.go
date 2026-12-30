package telemetry

import (
	"context"
	"errors"
	"net/url"
	"os"

	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
)

// NewProcessTracing opts into OTLP/HTTP only when an operator supplies an
// endpoint. The SDK handles the standard transport and sampling settings.
func NewProcessTracing(ctx context.Context, options TraceOptions) (*Tracing, error) {
	enabled := false
	for _, name := range []string{"OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"} {
		value := os.Getenv(name)
		if value == "" {
			continue
		}
		enabled = true
		endpoint, err := url.Parse(value)
		if err != nil || endpoint.Hostname() == "" || (endpoint.Scheme != "https" && endpoint.Scheme != "http") ||
			endpoint.User != nil || endpoint.ForceQuery || endpoint.RawQuery != "" || endpoint.Fragment != "" {
			return nil, errors.New(name + " must be an HTTP(S) URL without credentials, query, or fragment")
		}
	}
	if enabled {
		exporter, err := otlptracehttp.New(ctx)
		if err != nil {
			return nil, errors.New("initialize OTLP trace exporter")
		}
		options.Exporter = exporter
		tracing, err := NewTracing(options)
		if err != nil {
			_ = exporter.Shutdown(ctx)
		}
		return tracing, err
	}
	return NewTracing(options)
}
