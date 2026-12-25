# The pages. Types and lint are checked in CI: here they would only cost memory.
FROM node:26-alpine AS web
WORKDIR /src
COPY web/package.json web/package-lock.json ./
RUN npm ci --ignore-scripts --no-audit --no-fund
COPY web/ ./
RUN npx vite build

FROM golang:1.27.5-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/dist web/dist
# The commit, for /healthz. After the download, so that a new one keeps its cache.
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o /out/tomato ./cmd/tomato

FROM alpine:3.24
RUN adduser -D -u 10001 tomato
COPY --from=build /out/tomato /usr/local/bin/tomato
USER tomato
EXPOSE 8080
ENTRYPOINT ["tomato"]
CMD ["serve"]
