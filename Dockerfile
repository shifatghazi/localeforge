# syntax=docker/dockerfile:1
FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY . .
ARG CMD=server
RUN go mod tidy && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/app ./cmd/${CMD}

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/app /app
COPY samples/glossary.json /etc/localeforge/glossary.json
ENV GLOSSARY=/etc/localeforge/glossary.json
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/app"]
