// Copyright (c) 2023-2025 AccelByte Inc. All Rights Reserved.
// This is licensed software from AccelByte Inc, for limitations
// and restrictions contact your company contract manager.

package main

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"extend-custom-guild-service/pkg/common"
	"extend-custom-guild-service/pkg/observability"
	pb "extend-custom-guild-service/pkg/pb"
	"extend-custom-guild-service/pkg/service"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
)

const (
	callerTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	callerSpanID  = "00f067aa0ba902b7"
	grpcMethod    = "service.Service/GetGuildProgress"
)

// outboundStorage stands in for CloudSave: it makes one traced HTTP call, so a test can see what
// the app sends to the services it calls.
type outboundStorage struct {
	client *http.Client
	url    string
}

func (s outboundStorage) GetGuildProgress(ctx context.Context, _ string, _ string) (*pb.GuildProgress, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	return &pb.GuildProgress{GuildId: "guild-1"}, nil
}

func (s outboundStorage) SaveGuildProgress(_ context.Context, _ string, _ string, value *pb.GuildProgress) (*pb.GuildProgress, error) {
	return value, nil
}

type testApp struct {
	handler  http.Handler
	recorder *tracetest.SpanRecorder
	outbound chan http.Header
}

// newTestApp runs the real HTTP handler, gateway and gRPC handlers on local ports. Tracing is set
// up by InitTracing, with an in-memory recorder in place of the OTLP exporter.
func newTestApp(t *testing.T) *testApp {
	t.Helper()

	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	if _, err := observability.InitTracing(ctx, "test-app", "test", observability.AppTypeServiceExtension, "test-namespace"); err != nil {
		t.Fatalf("InitTracing: %v", err)
	}

	recorder := tracetest.NewSpanRecorder()
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))
	t.Cleanup(func() { otel.SetTracerProvider(previous) })

	outbound := make(chan http.Header, 1)
	downstream := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		outbound <- r.Header.Clone()
	}))
	t.Cleanup(downstream.Close)

	storage := outboundStorage{
		client: &http.Client{Transport: observability.NewTracingRoundTripper()},
		url:    downstream.URL,
	}

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	server := grpc.NewServer(grpc.StatsHandler(otelgrpc.NewServerHandler()))
	pb.RegisterServiceServer(server, service.NewMyServiceServer(nil, nil, nil, storage))
	go func() { _ = server.Serve(lis) }()
	t.Cleanup(server.Stop)

	basePath = "/guild"
	gateway, err := common.NewGateway(ctx, lis.Addr().String(), basePath)
	if err != nil {
		t.Fatalf("NewGateway: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	return &testApp{
		handler:  newGRPCGatewayHTTPServer(":0", gateway, logger, t.TempDir()).Handler,
		recorder: recorder,
		outbound: outbound,
	}
}

// get sends a guild progress request through the gateway and returns the headers the app sent on
// its outbound call.
func (a *testApp) get(t *testing.T, namespace string, headers map[string]string) http.Header {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, "/guild/v1/admin/namespace/"+namespace+"/progress/guild-1", nil)
	for key, value := range headers {
		req.Header.Set(key, value)
	}

	rec := httptest.NewRecorder()
	a.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	select {
	case outbound := <-a.outbound:
		return outbound
	case <-time.After(5 * time.Second):
		t.Fatal("the app made no outbound call")
		return nil
	}
}

// span waits for a span, because otelgrpc can end its spans just after the response is returned.
func (a *testApp) span(t *testing.T, name string, kind trace.SpanKind) sdktrace.ReadOnlySpan {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, span := range a.recorder.Ended() {
			if span.Name() == name && span.SpanKind() == kind {
				return span
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	var got []string
	for _, span := range a.recorder.Ended() {
		got = append(got, span.SpanKind().String()+" "+span.Name())
	}
	t.Fatalf("no %s span named %q; got %v", kind, name, got)
	return nil
}

// TestInboundTraceContinues covers each header format a caller can use: Emissary sends only W3C,
// and older callers send only B3.
func TestInboundTraceContinues(t *testing.T) {
	tests := []struct {
		name    string
		headers map[string]string
	}{
		{
			name:    "W3C only",
			headers: map[string]string{"traceparent": "00-" + callerTraceID + "-" + callerSpanID + "-01"},
		},
		{
			name: "B3 only",
			headers: map[string]string{
				"X-B3-TraceId": callerTraceID,
				"X-B3-SpanId":  callerSpanID,
				"X-B3-Sampled": "1",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := newTestApp(t)
			outbound := app.get(t, "my-game", tt.headers)

			gateway := app.span(t, "extend-gateway", trace.SpanKindServer)
			if got := gateway.Parent().SpanID().String(); got != callerSpanID {
				t.Errorf("gateway span parent = %s, want the caller's span %s", got, callerSpanID)
			}

			grpcClient := app.span(t, grpcMethod, trace.SpanKindClient)
			grpcServer := app.span(t, grpcMethod, trace.SpanKindServer)
			if grpcClient.Parent().SpanID() != gateway.SpanContext().SpanID() {
				t.Error("the gateway's gRPC CLIENT span is not a child of its HTTP SERVER span")
			}
			if grpcServer.Parent().SpanID() != grpcClient.SpanContext().SpanID() {
				t.Error("the gRPC SERVER span is not a child of the gateway's gRPC CLIENT span")
			}

			handler := app.span(t, "GuildService.GetGuildProgress", trace.SpanKindInternal)
			for _, span := range []sdktrace.ReadOnlySpan{gateway, grpcClient, grpcServer, handler} {
				if got := span.SpanContext().TraceID().String(); got != callerTraceID {
					t.Errorf("span %q trace ID = %s, want %s", span.Name(), got, callerTraceID)
				}
			}

			if got := outbound.Get("traceparent"); !strings.Contains(got, callerTraceID) {
				t.Errorf("outbound traceparent = %q, want trace %s", got, callerTraceID)
			}
			if got := outbound.Get("X-B3-TraceId"); got != callerTraceID {
				t.Errorf("outbound X-B3-TraceId = %q, want %s", got, callerTraceID)
			}
		})
	}
}

func TestInboundBaggageReachesOutboundCall(t *testing.T) {
	app := newTestApp(t)

	outbound := app.get(t, "my-game", map[string]string{
		"traceparent": "00-" + callerTraceID + "-" + callerSpanID + "-01",
		"baggage":     "team=blue",
	})

	if got := outbound.Get("baggage"); !strings.Contains(got, "team=blue") {
		t.Errorf("outbound baggage = %q, want it to contain team=blue", got)
	}
}
