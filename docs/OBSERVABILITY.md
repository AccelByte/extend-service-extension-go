# Observability in this Extend app

This app is instrumented for distributed tracing and structured logging with
[OpenTelemetry](https://opentelemetry.io/), and exports traces over OTLP. This document explains
what the app produces, how to configure it, what changed from earlier versions of this template,
and the convention/s to follow as you add your own endpoints and logic.

The conventions are part of AccelByte Extend's observability guidelines, which apply to every
Extend app type (service extension, function override, event handler) and every language the
templates are offered in. Following them means your app's telemetry lines up with the rest of the
platform.

## What you get

- **One trace per request, across every hop.** A REST call enters through the grpc-gateway, crosses
  into the gRPC server, and fans out to AccelByte Gaming Services (AGS) through the SDK. Each of
  those hops is instrumented and carries the trace context forward, so the whole request appears
  as a single trace:

  ```
  extend-gateway                                          SERVER    inbound REST request
  └── service.Service/CreateOrUpdateGuildProgress         CLIENT    gateway → gRPC server
      └── service.Service/CreateOrUpdateGuildProgress     SERVER
          └── GuildService.CreateOrUpdateGuildProgress    INTERNAL  your handler
              └── CloudsaveStorage.SaveGuildProgress      CLIENT    storage layer
                  └── HTTP POST                           CLIENT    the AGS SDK's own instrumentation
                      └── POST                            CLIENT    this app's outbound transport
  ```

- **Logs that join to their trace.** Logs are JSON on stdout. Every line logged with the context of
  a traced request carries `trace_id` and `span_id`, so you can jump from a log line to its trace
  and back:

  ```json
  {"timestamp":"2026-11-02T08:15:30.123456Z","level":"error","message":"cloudsave save guild progress failed","error":"...","trace_id":"4bf92f3577b34da6a3ce929d0e0e4736","span_id":"00f067aa0ba902b7"}
  ```

- **Interoperable context propagation.** The app reads and writes W3C Trace Context, W3C Baggage
  and B3 (multi-header) headers, so traces stay connected whether the caller or callee is another
  Extend app, an AGS service, or your own system.

- **Consistent identity and attributes.** Every span carries the same `service.name` the platform
  uses for your app, plus a fixed, documented set of attribute keys that dashboards can filter on.

## Configuration

Tracing stays **disabled until an OTLP endpoint is configured**, so the app always boots normally.
Observability never blocks startup.

| Variable | Default | Purpose |
|---|---|---|
| `OTEL_EXPORTER_OTLP_ENDPOINT` | *(unset: tracing off)* | OTLP collector endpoint, e.g. `http://localhost:4317`. Setting it turns tracing on. `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` also works if you want a traces-only endpoint. |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | `grpc` | `grpc` (port 4317) or `http/protobuf` (port 4318). Any other value turns tracing off and logs a warning. |
| `OTEL_SERVICE_NAME` | `extend-app-service-extension` | Reported as `service.name`, exactly as given. The Extend platform sets it to your app's name; set it yourself when running locally. |
| `AB_NAMESPACE` | `accelbyte` | The namespace the app is deployed to. Reported as `ags.namespace`. |
| `DEPLOYMENT_ENVIRONMENT` | *(unset)* | Reported as `deployment.environment.name`, e.g. `local`, `dev`. Optional. |
| `APP_VERSION` | `dev` | Reported as `service.version`. |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. |
| `LOG_FORMAT` | `json` | `json`, or `text` for easier reading during local development. Use `json` anywhere the logs are collected. |

The exporter also honours the other standard `OTEL_EXPORTER_OTLP_*` variables (headers, TLS,
timeouts), as described in the
[OpenTelemetry exporter configuration](https://opentelemetry.io/docs/specs/otel/protocol/exporter/).

Propagators are set in code, in `tracing.go`. This app ignores `OTEL_PROPAGATORS`, so any value set
for it, including the one the Extend platform provides, has no effect here.

> **Deployed apps:** support for OTLP trace export on the Extend platform is still being rolled
> out. Until it reaches your environment, tracing stays disabled in deployed apps built from this
> version of the template. The app runs normally, and logs still carry `trace_id` and `span_id`
> for requests that arrive with trace context.

To view traces while developing locally, see
[Test Observability](../README.md#test-observability) in the README.

## What changed from earlier versions of this template

Earlier versions of this template exported traces in Zipkin format and set up tracing inline in
`main.go`. This version adopts the Extend observability guidelines. If you built your app from an
earlier version, these are the differences:

| Area | Before | Now |
|---|---|---|
| Trace export | Zipkin, to `OTEL_EXPORTER_ZIPKIN_ENDPOINT` | OTLP, to `OTEL_EXPORTER_OTLP_ENDPOINT` (gRPC by default). `OTEL_EXPORTER_ZIPKIN_ENDPOINT` is no longer read. |
| Tracing when no endpoint is set | Tried to export to `http://localhost:9411` by default | Disabled cleanly; propagators are still installed so incoming trace IDs still reach the logs |
| `service.name` | The template code added an `extend-app-se-` prefix to the lowercased `OTEL_SERVICE_NAME` | `OTEL_SERVICE_NAME` exactly as given, which on the Extend platform is the app name with no prefix. The same in every language |
| Resource attributes | `service.name` only | Also `service.version`, `extend.app.type`, `ags.namespace`, the OpenTelemetry SDK defaults, and optionally `deployment.environment.name` |
| Propagators | B3 single-header, then W3C Trace Context and Baggage | W3C Trace Context, W3C Baggage, then B3 **multi-header** |
| REST gateway | Not instrumented: the REST leg had no span, and the caller's trace context was dropped before it reached the gRPC server | Instrumented on both sides of the gateway → gRPC hop, so a REST call and its caller share one trace |
| Outbound HTTP spans | Named `METHOD /path` (a new span name per namespace or record key); full URL recorded as-is | This app's span is named by method only; the path is in `url.full`, with every query-parameter value redacted. The AGS SDK adds its own span around it (see [A few choices explained](#a-few-choices-explained)) |
| Log fields | slog defaults (`time`, `level` upper-case, `msg`), with `traceID` on gRPC access logs only | `timestamp` (UTC, RFC 3339), `level` (lower-case), `message`, plus `trace_id` and `span_id` on every line logged with a traced context |
| Error reporting | Ad hoc | `RecordError` / `RecordClientError`, with each fault recorded exactly once |
| Code location | `pkg/common/tracerProvider.go` and `main.go` | `pkg/observability` |

### Upgrading an app built from an earlier version

1. Copy the [`pkg/observability`](../pkg/observability) package into your app and delete
   `pkg/common/tracerProvider.go`.
2. In `main.go`, replace the old tracer-provider and propagator setup with `InitLogging` and
   `InitTracing`, wrap the gateway handler with `otelhttp.NewHandler`, and install
   `observability.NewTracingRoundTripper()` as `http.DefaultTransport`. Use this template's
   [`main.go`](../main.go) as the reference.
3. Add the `otelgrpc` client handler to the gateway's dial, as in
   [`pkg/common/gateway.go`](../pkg/common/gateway.go).
4. Replace `OTEL_EXPORTER_ZIPKIN_ENDPOINT` with `OTEL_EXPORTER_OTLP_ENDPOINT` in your local `.env`
   and `docker-compose.yaml`.
5. If you have dashboards, alerts or saved queries that filter on `service_name="extend-app-se-…"`,
   update them to the bare app name. Traces recorded before and after the upgrade carry different
   service names.
6. If you parse your app's logs, update field names: `time` → `timestamp`, `msg` → `message`, and
   `level` values are now lower-case.
7. Move your own spans and log calls onto the conventions below.

## Where the code lives

The rest of this document refers to these files by name:

| File | What it holds |
|---|---|
| [`main.go`](../main.go) | Tracing and logging setup at startup, the traced gateway handler, the global outbound transport |
| [`main_test.go`](../main_test.go) | Checks that a request's trace and baggage survive the gateway, the gRPC server and an outbound call |
| [`pkg/observability/tracing.go`](../pkg/observability/tracing.go) | Exporter, resource, propagators, `StartSpan`, `DetachContext` |
| [`pkg/observability/transport.go`](../pkg/observability/transport.go) | CLIENT spans for outbound HTTP calls, `redactURL` |
| [`pkg/observability/errors.go`](../pkg/observability/errors.go) | `RecordError`, `RecordClientError` |
| [`pkg/observability/logging.go`](../pkg/observability/logging.go) | `InitLogging`, `traceHandler`, `LoggerFromContext` |
| [`pkg/observability/attributes.go`](../pkg/observability/attributes.go) | The attribute key registry and the platform's reserved labels (checked by [`attributes_test.go`](../pkg/observability/attributes_test.go)) |
| [`pkg/common/gateway.go`](../pkg/common/gateway.go) | The grpc-gateway's instrumented dial to the gRPC server |
| [`pkg/service/myService.go`](../pkg/service/myService.go) | The example gRPC handlers |
| [`pkg/storage/storage.go`](../pkg/storage/storage.go) | The example CloudSave storage layer |

## Conventions at a glance

| # | What it requires | Where it's applied here |
|---|---|---|
| 0 — span budget | Sample everything in the app; spend span detail on errors, not happy-path noise | `tracing.go`: `sdktrace.WithSampler(sdktrace.AlwaysSample())`. The platform applies its own sampling downstream, so the app itself keeps every span |
| 1 — service identity | `service.name` from `OTEL_SERVICE_NAME`, as-is; `deployment.environment.name` (not a bare `environment` key); never set the platform's reserved labels | `tracing.go: newResource` sets `service.name`, `service.version`, `extend.app.type`, `ags.namespace` (the namespace the app is deployed to, from `AB_NAMESPACE`) and, if configured, `deployment.environment.name`. It sets no reserved labels (`environment_name`, `product`, `scenario`, `union_namespace`, `game_namespace`, `app_name`, `job`, `instance`): the platform sets those itself and overwrites anything the app sends |
| 2 — exporter & propagation | OTLP exporter; propagators `tracecontext, baggage, b3multi`; startup never blocks on tracing | `tracing.go: InitTracing` disables tracing cleanly when no OTLP endpoint is configured, and installs propagators either way, so inbound trace context still reaches the logs |
| 3 — instrumentation scope | One tracer per app, not one per package or class | `tracing.go: Tracer()` / `tracerScope`: a single scope for the app's own spans, set once in `InitTracing`. Spans from `otelhttp` and `otelgrpc`, including the AGS SDK's `HTTP <method>` span, report those libraries' own scopes |
| 4 — span naming | `[package.]Type.Method`, low-cardinality, never an interpolated ID | `myService.go`: `GuildService.CreateOrUpdateGuildProgress`, `GuildService.GetGuildProgress`. `storage.go`: `CloudsaveStorage.{Save,Get}GuildProgress`. `transport.go`: this app's client span name is just `req.Method`, because SDK URLs embed namespace and record keys in the path; the path goes in the `url.full` attribute instead |
| 5 — attributes | One registry, named constants only, no secrets or PII | `attributes.go` is the single definition site; `attributes_test.go` enforces key syntax, uniqueness, and no collision with the reserved labels. `transport.go` also redacts every query-parameter *value* in `url.full` on this app's client spans (see `redactURL`), since OAuth, presigned and SDK URLs can carry tokens in the query string. The AGS SDK's own span is not redacted (see [A few choices explained](#a-few-choices-explained)) |
| 6 — events vs. attributes vs. spans | An attribute for a fact, an event for a timestamped moment, a child span for work that can fail on its own | Storage calls get CLIENT child spans (`storage.go`). No ad-hoc events yet; add one when a step is worth timestamping (a cache miss, a retry) but not worth its own span |
| 7 — errors & status | Exactly one error record per fault; the layer that *handles* the error records it, wrapping layers do not; expected client errors leave SERVER status `UNSET` | `storage.go` calls `RecordError` where the failure occurs; `myService.go` wraps that error into a gRPC status and returns **without** recording it again |
| 8 — context propagation | Inbound via instrumentation; outbound clients instrumented; the grpc-gateway HTTP hop instrumented; background work uses `DetachContext` | `main.go`: `otelhttp.NewHandler` wraps the gateway mux, and `otelgrpc.NewServerHandler` instruments the gRPC server. `pkg/common/gateway.go`: an `otelgrpc` client handler on the gateway's dial to the backend. `transport.go`: every outbound HTTP call through `http.DefaultTransport`, where it is installed, gets a CLIENT span with injected trace headers. SDK clients pick it up because `main.go` installs it before creating them |
| 9 — structured logging | JSON to stdout; `trace_id`/`span_id` in snake_case, omitted when no span is active; business code uses `LoggerFromContext` and the `…Context` methods | `logging.go: InitLogging` installs the JSON handler plus `traceHandler`; the HTTP and gRPC access logs pass the request context to the logger, so they pick up the active span automatically |

## A few choices explained

Three places do a little more than the baseline, each for a concrete reason worth understanding
before you change them.

1. **No manual `trace_id` field in the logging interceptor.** Once `InitLogging` installs
   `traceHandler`, every log record written with an active span gets `trace_id`/`span_id`
   automatically, as long as the call uses a `…Context` logging method (`InfoContext`,
   `ErrorContext`, …) or goes through `RecordError`. A plain `logger.Info(...)` can't be
   correlated, because the context (and therefore the span) never reaches the handler. Prefer the
   context-aware methods in business code.

2. **An `otelgrpc` client handler on the gateway's internal dial** (`pkg/common/gateway.go`).
   Wrapping the gateway mux with `otelhttp` only instruments the inbound HTTP leg. The gateway's
   dial to the backend gRPC server is a separate, real RPC hop; without a client-side handler on
   it, the trace context never crosses that hop and a single REST request shows up as two
   disconnected traces. If you add another gateway-fronted service, instrument its dial the same
   way.

3. **Query-parameter redaction and a body-aware client-span lifecycle in `transport.go`.** The
   client span ends when the response body is closed rather than when the request returns, so its
   duration covers body transfer and it can record a body-read error. And every query-parameter
   *value* in `url.full` is redacted, since outbound URLs can carry tokens or codes in the query
   string and `url.full` is otherwise exported as-is.

   The AGS SDK wraps its HTTP client in its own `otelhttp` transport, so each SDK call produces two
   CLIENT spans: the SDK's `HTTP <method>` span and, inside it, this app's `<method>` span. The
   redaction above applies only to this app's span; the SDK's span records the full URL, including
   any query string. The SDK's span is also marked as an error on 4xx and 5xx responses, while
   this app's span only records the status code and is marked as an error on transport or
   body-read failures.

## Logging a failure exactly once

Each fault is recorded one time, by the layer that handles it. A layer that only wraps an error
and returns it must **not** record it again; otherwise one failure becomes several ERROR log lines
and several recorded exceptions.

In this app, `storage.go` records a CloudSave failure at the point it occurs (it has the active
client span and the most context). `myService.go` then wraps that same error into a gRPC status and
returns it, without calling `RecordError` again. Watch for this shape whenever a gRPC handler calls
into a storage or client layer that already instruments its own errors.

Error status can still appear on several spans, and that is expected. `RecordError` is called once,
but the instrumentation sets status on its own spans from the result: for a gRPC `INTERNAL`,
`otelgrpc` marks the gRPC SERVER and CLIENT spans, and `otelhttp` marks `extend-gateway` because the
gateway returns a 500. The `GuildService.*` span in between stays `UNSET`.

## Patterns not used yet, and when to add them

This app is small, so a few parts of the toolkit aren't exercised yet. Reach for them when your
code grows into them:

- **Span events** (convention 6): add one the first time a handler has a moment worth timestamping
  but not worth a span of its own, such as a cache miss or a retry.
- **`DetachContext`** (convention 8): use it for fire-and-forget or background work (for example,
  publishing an event after the response is already sent) so the work stays attached to the trace
  without inheriting the request's deadline.
- **`RecordClientError`** (convention 7): use it for *expected* client outcomes (NOT_FOUND,
  ALREADY_EXISTS, INVALID_ARGUMENT). It logs at WARN and leaves SERVER span status `UNSET`, so
  normal client traffic doesn't turn error dashboards red. Today every CloudSave error here is
  treated as a genuine fault; wire this in once a not-found or already-exists outcome becomes
  distinguishable.
