FROM golang:1.27.3-alpine AS builder

WORKDIR /app

COPY go.mod go.sum ./

RUN go mod download

COPY . ./

RUN CGO_ENABLED=0 GOOS=linux go build -v -o roster-sync ./cmd/roster-sync/main.go

FROM gcr.io/distroless/static-debian13

ARG APP_VERSION
ENV APP_VERSION=${APP_VERSION}

COPY --from=builder /app/roster-sync /

ENTRYPOINT ["./roster-sync"]
