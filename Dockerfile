# Build arguments
ARG TARGETPLATFORM
ARG BUILDPLATFORM
ARG APP_VERSION=dev
ARG APP_COMMIT=none
ARG APP_BUILD_TIME=unknown

# Development stage with hot reload
FROM golang:1.26.12-alpine@sha256:e48d0fb2a2d1aa6959b08cc4424ac6ec0f166af3812b6beec13b56dfc401c674 AS dev

# Install air for hot reload
RUN go install github.com/air-verse/air@latest

WORKDIR /app

# Copy dependency files first (better layer caching)
COPY go.mod go.sum ./
RUN go mod download

# Copy source code
COPY . .

# Build arguments available in this stage
ARG APP_VERSION
ARG APP_COMMIT
ARG APP_BUILD_TIME

# Build binary with version/commit/build-time injected via ldflags.
# The main package variables are lowercase (`version`, `commit`, `buildTime`)
# — make sure -X targets match them exactly.
RUN CGO_ENABLED=0 GOOS=linux go build \
    -ldflags="-s -w \
      -X main.version=${APP_VERSION} \
      -X main.commit=${APP_COMMIT} \
      -X main.buildTime=${APP_BUILD_TIME}" \
    -o /go/bin/app \
    ./cmd/api

# Build healthcheck binary for distroless HEALTHCHECK
RUN CGO_ENABLED=0 GOOS=linux go build \
    -ldflags="-s -w" \
    -o /go/bin/healthcheck \
    ./cmd/healthcheck

# Production stage - minimal distroless image
FROM gcr.io/distroless/static-debian13:latest@sha256:4c2cd1dee442c9a99924a378c7c126fac8fef14771579ef567c3f2bdd7a5122a AS prod

ARG APP_VERSION

# Labels for image metadata (version from build arg)
LABEL maintainer="Cepat Kilat Teknologi"
LABEL description="SNMP OLT Monitoring Service for ZTE C320"
LABEL version="${APP_VERSION}"

# Environment
ENV APP_ENV=production

# Copy binaries from dev stage
COPY --from=dev /go/bin/app /app
COPY --from=dev /go/bin/healthcheck /healthcheck

# Expose port
EXPOSE 8081

# Healthcheck — hit /healthz every 30s, fail after 3s, allow 5s startup
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD ["/healthcheck"]

# Run as non-root user (distroless nonroot user)
USER nonroot:nonroot

# Entrypoint
ENTRYPOINT ["/app"]
