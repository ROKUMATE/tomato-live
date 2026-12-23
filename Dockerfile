FROM golang:1.27.5-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/tomato ./cmd/tomato

FROM alpine:3.24
RUN adduser -D -u 10001 tomato
COPY --from=build /out/tomato /usr/local/bin/tomato
USER tomato
EXPOSE 8080
ENTRYPOINT ["tomato"]
CMD ["serve"]
