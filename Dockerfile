FROM node:22-alpine AS web-build

WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine AS go-build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . ./
COPY --from=web-build /src/web/dist ./web/dist

ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG VERSION=dev

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
	go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" \
	-o /out/smtp-gateway ./cmd/server

FROM alpine:3

RUN apk add --no-cache ca-certificates tzdata \
	&& addgroup -S -g 10001 app \
	&& adduser -S -G app -u 10001 app

WORKDIR /app
COPY --from=go-build /out/smtp-gateway /app/smtp-gateway

USER app
EXPOSE 8080 2525 2587 2465

HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
	CMD wget -q -O /dev/null http://127.0.0.1:8080/healthz || exit 1

ENTRYPOINT ["/app/smtp-gateway"]
