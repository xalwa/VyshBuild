FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY internal ./internal
COPY cmd/file-store ./cmd/file-store
RUN CGO_ENABLED=0 go build -trimpath -o /service ./cmd/file-store

FROM scratch
COPY --from=build /service /service
ENTRYPOINT ["/service"]
