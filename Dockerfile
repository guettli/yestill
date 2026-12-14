FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /yestill . && mkdir /data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /yestill /yestill
COPY --from=build --chown=65532:65532 /data /data
ENV LISTEN_ADDR=:8080 DB_PATH=/data/yestill.db
VOLUME /data
EXPOSE 8080
USER nonroot
ENTRYPOINT ["/yestill"]
