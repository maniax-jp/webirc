# syntax=docker/dockerfile:1

# 画面をビルドする
FROM node:26-slim AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# サーバをビルドする。画面の部品も実行ファイルに入る
FROM golang:1.27 AS server
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /webirc ./cmd/webirc

# 実行用。シェルも入っていない最小の構成
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=server /webirc /webirc
EXPOSE 8080
HEALTHCHECK --interval=1m --timeout=10s --start-period=30s --start-interval=1s CMD ["/webirc", "healthcheck"]
# 初期値と同じだが、書いておく。書かないと、docker kill -s HUP で設定を読み直させた後に異常終了したとき、
# Docker が「利用者が止めた」とみなして、自動で起動し直さなくなる
STOPSIGNAL SIGTERM
ENTRYPOINT ["/webirc"]
