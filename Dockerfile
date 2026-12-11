# --- Builder ---
FROM docker.io/library/golang:1.27-alpine AS builder
RUN apk add --no-cache git
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /gix-server ./cmd/gix-server
RUN CGO_ENABLED=0 GOOS=linux go build -o /cost-estimator ./cmd/cost-estimator
RUN mkdir -p /app-web \
    && GOOS=js GOARCH=wasm go build -buildvcs=false -ldflags="-s -w" -o /app-web/gix.wasm ./cmd/gix \
    && gzip -kf /app-web/gix.wasm \
    && cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" /app-web/wasm_exec.js

# --- Production ---
FROM docker.io/library/alpine:3.24.1

# Security: Create a non-root user
RUN addgroup -S gixgroup && adduser -S gixuser -G gixgroup

WORKDIR /home/gixuser
RUN apk --no-cache add ca-certificates

# Copy binaries and hosted Gio WebAssembly bundle from builder
COPY --from=builder /gix-server .
COPY --from=builder /cost-estimator .
COPY --from=builder /app-web /app/web

# Security: Change ownership to non-root user
RUN chown -R gixuser:gixgroup /home/gixuser /app/web

# Security: Switch to non-root user
USER gixuser

EXPOSE 8080
EXPOSE 8081

# Default command, overridden in K8s for the estimator
CMD ["./gix-server"]
