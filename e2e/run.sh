#!/bin/sh
# 通しのテストを動かす。引数は playwright test に渡す(例: e2e/run.sh -g T54)。
# KEEP=1 を付けると、終わった後も環境を残し、次はそのまま使う。
# ALONE=1 を付けると、--project=alone のテストだけを動かせる。
# DENSE=1 を付けると、画面を高密度の表示にして動かす(表示の設定そのものを確かめるテストは除く)。
set -eu
cd "$(dirname "$0")"
UID="$(id -u)" GID="$(id -g)" DOCKER_GID="$(stat -c %g /var/run/docker.sock)" HOST_DIR="$PWD"
export UID GID DOCKER_GID HOST_DIR
image="${WEBIRC_IMAGE:-webirc:dev}"
compose() { docker compose --progress quiet "$@"; }
# 配布する構成から、いくつも動かすと重なる項目だけを除く
sed -e '/^    container_name:/d' -e '/^    ports:/,/^      - /d' -e '/^    restart:/d' ../docker-compose.yml > base.yml

if [ -z "${KEEP:-}" ] || [ -z "$(compose ps -q webirc)" ]; then
  compose down -v
  rm -rf run results
  mkdir -p run/tls run/one/config run/one/data run/two/config run/two/data results
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 30 -subj /CN=web \
    -addext subjectAltName=DNS:web -keyout run/tls/key.pem -out run/tls/cert.pem 2>/dev/null
  hash="$(echo 'tameshi-no-kagi' | docker run --rm -i "$image" hash-password | grep -o 'argon2id:[^" ]*' | head -n 1)"
  configure() { # フォルダ、公開パス、nick、新しいチャンネルに付けるモード、タイトルの投稿を使うか
    sed -e "s|@HASH@|$hash|; s|@PATH@|$2|; s|@NICK@|$3|; s|@MODE@|$4|; s|\"@TITLE@\"|$5|" config.yaml > "run/$1/config/config.yaml"
  }
  configure one webirc Taro +sn false
  configure two webirc2 Jiro '' true
  compose up -d --wait irc webirc webirc2 web
fi

status=0
compose --profile tests build -q tests
[ -z "${DENSE:-}" ] || set -- "$@" --grep-invert 'T68|T69|T99'
compose --profile tests run --rm tests npx playwright test "$@" || status=$?
if [ -z "${KEEP:-}" ]; then
  [ "$status" = 0 ] || compose logs --no-color webirc webirc2 > results/webirc.log 2>&1
  compose down -v
fi
exit "$status"
