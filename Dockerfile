FROM golang:1.27.5-alpine AS build
WORKDIR /src

# Modules are copied first so code changes reuse the downloaded layer.
COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -o /out/server ./cmd/server

FROM alpine:3.25
RUN adduser -D -H app
WORKDIR /app
COPY --from=build /out/server ./server
# The server reads static files from ./web, relative to the working directory.
COPY web ./web
USER app
EXPOSE 8080
# Exec form: the server is PID 1 and receives SIGTERM, which starts its
# graceful shutdown.
ENTRYPOINT ["./server"]
