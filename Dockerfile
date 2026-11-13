FROM --platform=$BUILDPLATFORM golang:1.24-alpine AS builder
ARG TARGETOS
ARG TARGETARCH

WORKDIR /src
COPY go.mod ./
COPY . .

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -ldflags="-s -w" -o /out/image-pipeline .

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=builder /out/image-pipeline /app/image-pipeline
ENV PORT=8080
ENV DATA_DIR=/data
EXPOSE 8080
ENTRYPOINT ["/app/image-pipeline"]
CMD ["serve"]
