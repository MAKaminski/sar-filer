# sar-filer: one static binary, one small image.
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/sar ./cmd/sar

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata && adduser -D -u 10001 sar && mkdir -p /data && chown sar:sar /data
COPY --from=build /out/sar /usr/local/bin/sar
USER sar
ENV SAR_EVIDENCE_DIR=/data/evidence
VOLUME ["/data"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["sar"]
CMD ["serve", "--addr", ":8080"]
