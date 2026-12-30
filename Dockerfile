# Authway Central API - Multi-stage Production Dockerfile
# This Dockerfile builds the Central API which is part of the main authway module

# Build stage
FROM golang:1.27-alpine AS builder

# The API is pure Go: no C toolchain is installed, so a base image update
# costs this layer seconds rather than a compiler download.
RUN apk add --no-cache git ca-certificates tzdata

# Set working directory
WORKDIR /app

# Copy go mod files first for better caching
COPY go.mod go.sum ./

# Download dependencies
RUN go mod download

# Copy source code
COPY apps/central/ ./apps/central/
COPY packages/mail/ ./packages/mail/

# Build the application with optimizations
# Central API is part of the authway module, so we build from the module root
# APP_VERSION build arg is stamped into main.version (→ /health) so the
# deployed binary's version is observable and CD drift is detectable.
# Defaults to a timestamp when unset (local builds); release pipelines
# should pass the git tag (e.g. `--build-arg APP_VERSION=0.3.1`).
ARG APP_VERSION
RUN CGO_ENABLED=0 GOOS=linux go build \
    -ldflags="-w -s -X main.version=${APP_VERSION:-$(date +%Y%m%d-%H%M%S)}" \
    -o authway-api authway/apps/central/api/cmd

# What the modules in it are licensed under. A module without a license file
# stops the build.
COPY deploy/licenses-go.sh ./deploy/licenses-go.sh
RUN CGO_ENABLED=0 GOOS=linux sh deploy/licenses-go.sh authway/apps/central/api/cmd > third-party-server.txt

# Production stage
FROM alpine:latest AS production

# Install runtime dependencies
RUN apk --no-cache add ca-certificates tzdata curl

# Create app user
RUN adduser -D -s /bin/sh authway

# Set working directory
WORKDIR /home/authway

# Copy binary from builder stage
COPY --from=builder /app/authway-api ./app

# This program's license and those of the software built into it
COPY LICENSE /licenses/LICENSE
COPY --from=builder /app/third-party-server.txt /licenses/third-party-server.txt

# Create logs directory and set ownership
RUN mkdir -p logs && chown -R authway:authway logs

# Switch to app user
USER authway

# Expose port (can be overridden at runtime)
EXPOSE 8080

# Health check (can be overridden at runtime)
HEALTHCHECK --interval=30s --timeout=10s --start-period=5s --retries=3 \
    CMD curl -f http://localhost:${PORT:-8080}/health || exit 1

# Run the application
CMD ["./app"]