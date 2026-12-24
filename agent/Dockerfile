FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod main.go report.go services.go ./
RUN CGO_ENABLED=0 go build -trimpath -o /agent .

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /agent /overline-agent
USER 65534:65534
ENTRYPOINT ["/overline-agent"]
