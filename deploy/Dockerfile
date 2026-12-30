FROM node:26-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
# The help inside the app is made from these.
COPY README.md SECURITY.md CONTRIBUTING.md /src/
COPY docs /src/docs
COPY deploy /src/deploy
RUN npm run build

FROM golang:1.27-alpine AS server
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/K0I05/signalsmesh/internal/api.Version=${VERSION}" -o /signalsmesh ./cmd/signalsmesh
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /smctl ./cmd/smctl
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/K0I05/signalsmesh/internal/edge.Version=${VERSION}" -o /smedge ./cmd/smedge

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=server /signalsmesh /signalsmesh
COPY --from=server /smctl /smctl
COPY --from=server /smedge /smedge
EXPOSE 8080 1883 5027 1700/udp
ENTRYPOINT ["/signalsmesh"]
