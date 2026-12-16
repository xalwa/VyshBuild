FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod main.go ./
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -o /service .

FROM scratch
COPY --from=build /service /service
ENTRYPOINT ["/service"]
