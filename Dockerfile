# Build from this directory: docker build -t hysp-llm-router .
FROM golang:1.25-bookworm AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 go build \
    -trimpath \
    -ldflags="-s -w" \
    -o /out/hysp-llm-router \
    ./cmd/hysp-llm-router

FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=build /out/hysp-llm-router /hysp-llm-router

USER nonroot:nonroot

EXPOSE 8080

ENTRYPOINT ["/hysp-llm-router"]
CMD ["-config", "/etc/hysp-llm-router/config.yaml"]
