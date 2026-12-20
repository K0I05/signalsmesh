FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.25-alpine AS server
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/K0I05/thingsvue/internal/api.Version=${VERSION}" -o /thingsvue ./cmd/thingsvue

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=server /thingsvue /thingsvue
EXPOSE 8080
ENTRYPOINT ["/thingsvue"]
