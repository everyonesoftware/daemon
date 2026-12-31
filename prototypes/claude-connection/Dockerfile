# Throwaway prototype: deliberately ships no Claude Code.
FROM golang:1.25-bookworm AS build
WORKDIR /src
COPY go.mod *.go page.html ./
RUN go vet . && CGO_ENABLED=0 go build -o /harness .

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates && rm -rf /var/lib/apt/lists/* && useradd -u 65532 -m app && mkdir /data && chown app /data
COPY --from=build /harness /harness
USER app
EXPOSE 8099
ENTRYPOINT ["/harness"]
