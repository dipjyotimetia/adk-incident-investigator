FROM golang:1.27.5-trixie AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/investigator ./cmd/investigator \
    && CGO_ENABLED=0 go build -o /out/payments ./cmd/payments \
    && CGO_ENABLED=0 go build -o /out/mcp ./cmd/mcp \
    && CGO_ENABLED=0 go build -o /out/approve ./cmd/approve \
    && CGO_ENABLED=0 go build -o /out/eval ./cmd/eval \
    && CGO_ENABLED=0 go build -o /out/fraud ./cmd/fraud \
    && CGO_ENABLED=0 go build -o /out/dispute ./cmd/dispute \
    && CGO_ENABLED=0 go build -o /out/scheduler ./cmd/scheduler \
    && CGO_ENABLED=0 go build -o /out/adkweb ./cmd/adkweb

FROM debian:trixie-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/ /usr/local/bin/
COPY runbooks /app/runbooks
COPY deploy/flagd /app/flags
WORKDIR /app
USER nobody
EXPOSE 8080
ENTRYPOINT []
CMD ["investigator"]
