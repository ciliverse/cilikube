FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY pkg/volumetest ./pkg/volumetest
COPY cmd/volume-check ./cmd/volume-check
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /volume-check ./cmd/volume-check

FROM scratch
COPY --from=build /volume-check /volume-check
USER 65532:65532
ENTRYPOINT ["/volume-check"]
