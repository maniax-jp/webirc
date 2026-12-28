# 通しのテストを動かす環境。テストの中でコンテナを作り直すために、docker の命令も入れる
FROM mcr.microsoft.com/playwright:v1.66.1-noble
COPY --from=docker:29-cli /usr/local/bin/docker /usr/local/bin/docker
COPY --from=docker:29-cli /usr/local/libexec/docker/cli-plugins/docker-compose /usr/local/libexec/docker/cli-plugins/docker-compose
WORKDIR /e2e
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
